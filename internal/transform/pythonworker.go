package transform

import (
	"bufio"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/decode"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// PythonLibraries are the third-party libraries the image installs, under the
// names a collector may declare them by: the package name or the import name.
var PythonLibraries = map[string]bool{"lxml": true, "PyYAML": true, "yaml": true, "python-dateutil": true, "dateutil": true}

// Python scripts run in long-lived worker interpreters, not in a fresh
// process per scrape. Starting CPython and importing lxml, PyYAML or dateutil
// takes tens to hundreds of milliseconds, while a typical collector script
// runs in well under one. A worker pays the start-up once and then serves
// scrape after scrape.
//
// Isolation. A worker only ever runs one collector's scripts. Workers are
// pooled per collector, interpreter, declared libraries, output limit and
// script text. So a script cannot see or disturb another collector's state,
// and a reloaded script gets fresh workers instead of inheriting the old
// one's module state. Each run gets a fresh set of globals. The same sandbox
// as before is installed once, at start-up, before any script runs.
//
// Protocol. Requests go to the worker on file descriptor 3 and answers come
// back on file descriptor 4, one JSON document per line. Neither is stdin or
// stdout, so a script that prints, or reads stdin, cannot corrupt the stream.
// Its output is captured per run, as before. The worker's stdin and stdout
// are /dev/null, and stderr is kept, bounded, for error messages.
//
// A worker that has read and parsed a request says so on a line of its own
// before it runs the script, and then answers with the result
// (pythonWorker.call).
//
// Time. limits.script_timeout bounds the run of a script. Its clock starts
// when the worker says it has the request. It does not bound:
//   - the interpreter's start, which, with importing the collector's
//     declared libraries, has its own budget;
//   - handing the worker the request, which takes as long as the response
//     is large. That is bounded by the probe's deadline, and by
//     pythonHandoverTimeout where that is later or there is none.
// A script that overruns is not interrupted inside the interpreter, because
// Python cannot do that reliably. Instead the worker is killed, and the next
// scrape starts another. A script that the probe's deadline ends first is
// stopped the same way, but reported and counted as that, not as overrunning
// script_timeout.
//
// Lifetime. A worker that fails in any way is discarded. A healthy one is
// reused up to pythonWorkerMaxRuns times, so a slow leak in a script or a
// library cannot grow without bound. Once a burst of concurrent scrapes has
// passed, at most --python.max-idle-workers are kept per pool. The default is
// one, since each is a process of 11 MB or more that a collector scraped one
// at a time never uses. 0 keeps none, and each worker stops when its run
// ends. Idle workers are stopped after --python.idle-timeout, two minutes by
// default. This is checked every PythonPool.ReapInterval whether or not
// anything runs Python, so a collector nobody scrapes any more does not keep
// its interpreters. Two minutes is twice the longest scrape interval in
// common use: a collector scraped every minute or more often keeps its one
// worker warm through a late or a missed scrape, instead of paying for an
// interpreter's start every time.
//
// A reload at once stops the idle workers of scripts it removed or changed,
// and stops those still busy when they finish. It does the same for the
// workers of a collector it removed, whose statistics are retired
// (PythonStats), even if a later reload has brought the collector back as it
// was by then: that one starts workers of its own.
//
// An idle worker can die: the kernel may kill it for memory, and a script
// can arm a signal that outlives its run. A worker found dead when it is
// taken from the pool is replaced. One that turns out dead before it took
// the request, when nothing of the script has run, costs the scrape another
// worker instead of a failure (PythonPool.run).
//
// When the exporter exits, an idle worker sees its request pipe close and
// exits too. A busy one is not reading the pipe, and when the exporter is
// killed nobody is left to stop it. So every worker also watches for the
// process that started it: a launcher thread checks once a second whether
// its parent is still that process, and ends the worker when it is not. The
// worker does this itself, instead of asking the kernel to signal it when
// its parent dies, because that request is tied to the exporter thread that
// started the worker, which the Go runtime may end long before the exporter
// does.

const (
	// pythonStartupTimeout is how long an interpreter may take to say it is
	// ready: every pool's start timeout, which only a test changes
	// (PythonPool.SetStartTimeout).
	pythonStartupTimeout = 10 * time.Second
	// pythonHandoverTimeout is how long a worker may take to read and parse a
	// request when the probe's deadline does not end it sooner. It is far
	// longer than the largest response takes, and short enough that a worker
	// that has stopped reading does not hold a scrape without a deadline forever.
	pythonHandoverTimeout = 30 * time.Second
	pythonWorkerMaxRuns   = 1000
	// PythonDefaultMaxIdleWorkers is the default of --python.max-idle-workers.
	PythonDefaultMaxIdleWorkers = 1
	// PythonDefaultIdleTimeout is the default of --python.idle-timeout.
	PythonDefaultIdleTimeout = 2 * time.Minute
	// pythonLeastIdleTimeout is the shortest --python.idle-timeout: below a
	// second the reaper would wake all the time for workers that hardly
	// outlive their run, which --python.max-idle-workers=0 does outright.
	pythonLeastIdleTimeout = time.Second
	// pythonWorkerReapInterval is how often, at most, idle workers are
	// checked against the idle timeout (PythonPool.ReapInterval).
	pythonWorkerReapInterval = time.Minute
	pythonStderrTail         = 4096
	pythonDefaultMaxOutput   = 1 << 20
)

var (
	errPythonTimeout        = errors.New("python script timed out")
	errPythonOutputTooLarge = errors.New("python output exceeds limit")
)

// pythonDeadlineError is a run the probe's deadline ended, rather than
// limits.script_timeout: started says whether the script had started, and
// ran for how long it had run.
type pythonDeadlineError struct {
	started bool
	ran     time.Duration
}

func (e pythonDeadlineError) Error() string {
	return "the probe's deadline ended the python script"
}

// Unwrap makes the error the deadline it is.
func (e pythonDeadlineError) Unwrap() error { return context.DeadlineExceeded }

// pythonWorkerGone is a worker found dead before it took a request, so that
// nothing of the script has run and another worker can run it.
type pythonWorkerGone struct{ err error }

func (e pythonWorkerGone) Error() string { return e.err.Error() }

func (e pythonWorkerGone) Unwrap() error { return e.err }

// pythonRequestTaken is the line a worker writes when it has read and parsed
// a request, before it runs the script.
const pythonRequestTaken = `{"started": true}`

// The other lines a worker cannot do without, as the launcher writes them,
// with the ", " and ": " separators json.dumps uses: the line saying it is
// ready, the answer to a transform's script that emitted no metric and
// printed nothing, and the answer to a pre-script that printed nothing and
// left None in data.
const (
	pythonReadyLine          = `{"ok": true, "ready": true}`
	pythonEmptyMetricsAnswer = `{"ok": true, "log": "", "metrics": []}`
	pythonNoDataAnswer       = `{"ok": true, "log": "", "data": null}`
)

// MinPythonOutputBytes is the smallest value a set limits.max_output_bytes
// may have: 38 bytes. That is the longest of the lines every worker must get
// through the limit, without the line break, which is not counted
// (readAnswers).
//   - Under 27 bytes the worker's ready line does not fit, so no worker
//     starts and every scrape fails as a failed start.
//   - From 27 bytes a worker starts and says of each request that it has it
//     (17 bytes), and its errors are cut to fit (failed). An answer is not
//     cut. The shortest answer a pre-script gets is 34 bytes with a
//     one-digit number left in data, 35 with {}, [] or "", and 37 with
//     None. The shortest a transform's script gets is the 38 of no metric.
//
// Those figures are for a script that prints nothing; what it prints is in
// the answer's log. So under a smaller limit a transform's script could only
// fail, and a pre-script could leave in data nothing written longer than
// None. The configuration is refused with such a limit when it loads
// (config.Validate), and also by the schema where the size is a number.
//
// The loader holds this floor, not the worker and not the pool. A worker
// runs under whatever limit it is given and cuts an error to it, which the
// tests of that rely on. A test holds the constant to what the launcher
// writes, so it cannot fall behind when an answer gains or loses a key.
const MinPythonOutputBytes = max(len(pythonReadyLine), len(pythonRequestTaken), len(pythonEmptyMetricsAnswer), len(pythonNoDataAnswer))

// pythonLibraryModules are the modules a declared library preloads. Importing
// them at start-up keeps their import time out of script_timeout, and lets a
// library that imports a module the sandbox blocks, such as threading, load
// before the sandbox is installed.
var pythonLibraryModules = map[string][]string{
	"lxml":            {"lxml", "lxml.etree", "lxml.html"},
	"PyYAML":          {"yaml"},
	"yaml":            {"yaml"},
	"python-dateutil": {"dateutil", "dateutil.parser", "dateutil.tz"},
	"dateutil":        {"dateutil", "dateutil.parser", "dateutil.tz"},
}

// pythonSpec says which workers a script may run in.
type pythonSpec struct {
	Path      string
	Collector string
	Modules   []string
	MaxOutput int
	// MaxMemory bounds the worker's address space (RLIMIT_AS); 0 leaves it
	// unbounded.
	MaxMemory int64
	Scripts   string // a digest of the collector's scripts
	// stats are the statistics the run counts in, when it took them as it
	// began (PythonPool.statsOf). A run that names none counts in those kept
	// under Collector. They play no part in which workers the script may run
	// in (key).
	stats *PythonStats
}

func pythonWorkerSpec(pythonPath string, c *model.Collector) pythonSpec {
	seen := map[string]bool{}
	var modules []string
	for _, lib := range append(append([]string(nil), c.Transform.Libraries...), c.Transform.RequiredLibs...) {
		for _, module := range pythonLibraryModules[lib] {
			if !seen[module] {
				seen[module] = true
				modules = append(modules, module)
			}
		}
	}
	sort.Strings(modules)
	maxOutput := int(min(c.Limits.MaxOutputBytes, math.MaxInt32))
	if maxOutput <= 0 {
		maxOutput = pythonDefaultMaxOutput
	}
	digest := sha256.Sum256([]byte(c.Transform.PreScript + "\x00" + c.Transform.Script))
	return pythonSpec{Path: pythonPath, Collector: c.Name, Modules: modules, MaxOutput: maxOutput, MaxMemory: int64(c.Limits.MaxScriptMemory), Scripts: hex.EncodeToString(digest[:8])}
}

func (s pythonSpec) key() string {
	return strings.Join([]string{s.Path, s.Collector, strings.Join(s.Modules, ","), strconv.Itoa(s.MaxOutput), strconv.FormatInt(s.MaxMemory, 10), s.Scripts}, "\x00")
}

// PythonPool keeps the Python workers that run collector scripts, idle ones
// ready for the next run of the same script, and counts what they do for the
// self-metrics.
type PythonPool struct {
	mu      sync.Mutex
	idle    map[string][]*pythonWorker
	started atomic.Int64
	// stats are kept per collector, under mu. They cost a map lookup per run,
	// and are published only with verbose self-metrics
	// (exporter/verbosemetrics.go). They belong to a collector for as long as
	// it stays: a reload that removes it retires them (Retire), and a
	// collector added again under the name gets new ones, from zero.
	stats map[string]*PythonStats
	// departed holds what was counted for the collectors whose statistics were
	// retired, plus what their runs and workers have counted since. It is
	// shown under no collector, and is part of the pool's whole count
	// (PoolSnapshot), which therefore never goes backwards. It is also the
	// statistics of a run whose collector was removed before the run took any
	// (Departed).
	departed PythonStats
	// busy counts the workers of each key that are running a script, and
	// obsolete holds the keys a reload dropped while some of their workers
	// were busy; those are stopped when they finish.
	busy     map[string]int
	obsolete map[string]bool
	// closed pools keep no worker: an idle one is stopped at once, and a busy
	// one when it finishes.
	closed bool
	// maxWorkers, when positive, bounds how many workers are alive at once
	// (starting, busy or idle), across all collectors (--python.max-workers).
	// live counts them. waiting holds the runs waiting for a worker, in line.
	// A worker going idle or stopping wakes only the first of them, which any
	// such change lets through: it takes the idle worker, evicts it, or starts
	// one in place of the stopped worker. This avoids every waiter racing for
	// it.
	maxWorkers int
	live       int
	waiting    []chan struct{}
	// maxIdle is how many workers of a script are kept idle
	// (--python.max-idle-workers), and IdleTimeout how long one is kept
	// (--python.idle-timeout); both are read under mu.
	maxIdle     int
	idleTimeout time.Duration
	// start starts a worker: startPythonWorker. It is a field so a test can
	// give the pool a stand-in whose start-up takes the time the test says,
	// rather than what an interpreter takes on the machine as it is loaded.
	start func(ctx context.Context, spec pythonSpec) (*pythonWorker, error)
	// leastScriptTimeout, when positive, is the least time a script is given,
	// whatever its limits.script_timeout (SetLeastScriptTimeout). It is for
	// the tests, as start is.
	leastScriptTimeout atomic.Int64
	// startTimeout is how long an interpreter the pool starts may take to
	// say it is ready: pythonStartupTimeout, but in the tests
	// (SetStartTimeout).
	startTimeout atomic.Int64
}

// Why a worker stopped, and how a run ended: bounded sets, so they can be
// label values.
const (
	pythonStopTimeout     = "timeout"
	pythonStopDeadline    = "deadline"
	pythonStopCrash       = "crash"
	pythonStopOutputLimit = "output_limit"
	pythonStopCancelled   = "cancelled"
	pythonStopRetired     = "retired"
	pythonStopSurplus     = "surplus"
	pythonStopIdle        = "idle"
	pythonStopReload      = "reload"
	pythonStopEvicted     = "evicted"

	pythonRunOK          = "ok"
	pythonRunScriptError = "script_error"
	pythonRunTimeout     = "timeout"
	pythonRunDeadline    = "deadline"
	pythonRunOutputLimit = "output_limit"
	pythonRunFailed      = "failed"
)

// PythonStopReasons and PythonRunOutcomes are every reason a worker stops and
// every way a run ends, so each has a series from the start.
var (
	PythonStopReasons = []string{pythonStopTimeout, pythonStopDeadline, pythonStopCrash, pythonStopOutputLimit, pythonStopCancelled, pythonStopRetired, pythonStopSurplus, pythonStopIdle, pythonStopReload, pythonStopEvicted}
	PythonRunOutcomes = []string{pythonRunOK, pythonRunScriptError, pythonRunTimeout, pythonRunDeadline, pythonRunOutputLimit, pythonRunFailed}
)

// PythonStats is one collector's worker statistics, as a run counts in them.
// A run takes them once, when its trip begins, and counts in them and no
// others however the run ends. A worker counts in the statistics of the run
// that started it for as long as it lives, and serves only runs that count
// in them (acquire). So a run or worker that outlives its collector, removed
// by a reload, is counted nowhere a collector shows. Nor is it counted for a
// collector added again under the name, which has its own statistics and
// its own workers. Every worker a collector's series show is one whose start
// they counted, and whose stop they will count.
type PythonStats struct {
	// pool is the pool that keeps them, and never changes. retired says the
	// collector they belonged to is gone (Retire); what counts in them is
	// then counted in the pool's departed. retired is read and set under the
	// pool's mu, like the counts.
	pool           *PythonPool
	retired        bool
	starting, busy int
	starts         uint64
	startFailures  uint64
	stops          map[string]uint64
	runs           map[string]uint64
}

// pythonPoolRef is the exporter's worker pool. It is behind an atomic pointer
// only so that each test can run against its own pool (IsolatePythonWorkers).
// The counts a test checks are then its own, whatever ran before it, in
// whatever order, however often.
var pythonPoolRef atomic.Pointer[PythonPool]

func init() { pythonPoolRef.Store(newPythonPool()) }

// PythonWorkers returns the worker pool.
func PythonWorkers() *PythonPool { return pythonPoolRef.Load() }

// IsolatePythonWorkers puts a fresh worker pool in place of the current one
// and returns what puts the previous pool back, stopping the fresh pool's
// workers. It is for tests, which read the pool's counts, and must not run in
// parallel with anything else using the pool.
func IsolatePythonWorkers() (restore func()) {
	pool := newPythonPool()
	previous := pythonPoolRef.Swap(pool)
	return func() {
		pythonPoolRef.Store(previous)
		pool.shutdown()
	}
}

func newPythonPool() *PythonPool {
	pool := &PythonPool{idle: map[string][]*pythonWorker{}, stats: map[string]*PythonStats{}, busy: map[string]int{}, obsolete: map[string]bool{}, start: startPythonWorker, maxIdle: PythonDefaultMaxIdleWorkers, idleTimeout: PythonDefaultIdleTimeout}
	pool.departed = PythonStats{pool: pool, retired: true, stops: map[string]uint64{}, runs: map[string]uint64{}}
	pool.startTimeout.Store(int64(pythonStartupTimeout))
	return pool
}

// SetLeastScriptTimeout gives every script the pool runs at least this long,
// whatever its limits.script_timeout; 0 holds each to its own again. It is
// for tests. A one-millisecond script overruns the default 100ms on a busy
// enough machine, such as a test runner under the race detector alongside
// other packages' tests. A test that is not about the timeout then fails
// because of it. Such a test runs against a pool that gives its scripts a
// minute, which a slow machine makes slower but never fails. A test of the
// timeout itself sets 0.
func (p *PythonPool) SetLeastScriptTimeout(least time.Duration) {
	p.leastScriptTimeout.Store(int64(least))
}

// SetStartTimeout sets how long an interpreter the pool starts may take to
// say it is ready, which is ten seconds in the exporter. It is for tests. On
// a busy enough machine, an interpreter that starts in a tenth of a second
// can take more than the ten, and a test that is not about the start then
// fails because of it. Such a test runs against a pool that gives the start
// a minute, as it gives a script (SetLeastScriptTimeout). A test of the
// limit itself sets a short one, and starts something that never says it is
// ready.
func (p *PythonPool) SetStartTimeout(limit time.Duration) {
	p.startTimeout.Store(int64(limit))
}

// SetMaxWorkers bounds the workers alive at once, of every collector
// together; 0 leaves them unbounded.
func (p *PythonPool) SetMaxWorkers(limit int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.maxWorkers = limit
	// A higher limit may let every waiter through.
	for len(p.waiting) > 0 {
		p.notifyLocked()
	}
}

// ValidateMaxWorkers refuses a negative --python.max-workers.
func ValidateMaxWorkers(limit int) error {
	if limit < 0 {
		return fmt.Errorf("--python.max-workers must not be negative, got %d", limit)
	}
	return nil
}

// SetMaxIdleWorkers is how many workers of each script are kept idle once
// their runs end; 0 keeps none, so each worker stops when its run ends. It
// bounds the workers that go idle after it is set, and is set before the
// exporter runs any script.
func (p *PythonPool) SetMaxIdleWorkers(limit int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.maxIdle = limit
}

// ValidateMaxIdleWorkers refuses a negative --python.max-idle-workers.
func ValidateMaxIdleWorkers(limit int) error {
	if limit < 0 {
		return fmt.Errorf("--python.max-idle-workers must not be negative, got %d", limit)
	}
	return nil
}

// SetIdleTimeout is how long an idle worker is kept unused before it is
// stopped.
func (p *PythonPool) SetIdleTimeout(timeout time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.idleTimeout = timeout
}

// ValidateIdleTimeout refuses a --python.idle-timeout under a second.
func ValidateIdleTimeout(timeout time.Duration) error {
	if timeout < pythonLeastIdleTimeout {
		return fmt.Errorf("--python.idle-timeout must be at least %s, got %s; --python.max-idle-workers=0 keeps no worker idle", pythonLeastIdleTimeout, timeout)
	}
	return nil
}

// ReapInterval is how often ReapLoop should check the idle workers: every
// minute, or every half the idle timeout when that is shorter, so a worker
// is stopped at most half its timeout late, rather than a minute late for a
// timeout of a few seconds.
func (p *PythonPool) ReapInterval() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return min(pythonWorkerReapInterval, p.idleTimeout/2)
}

// notifyLocked wakes the first run waiting for a worker; mu is held.
func (p *PythonPool) notifyLocked() {
	if len(p.waiting) == 0 {
		return
	}
	first := p.waiting[0]
	p.waiting = p.waiting[1:]
	close(first)
}

// stopLocked stops a worker that is no longer counted as busy or idle, and
// frees its place; mu is held.
func (p *PythonPool) stopLocked(worker *pythonWorker) {
	worker.stop()
	p.live--
	p.notifyLocked()
}

// statsLocked returns a collector's statistics, creating them; mu is held.
func (p *PythonPool) statsLocked(collector string) *PythonStats {
	st := p.stats[collector]
	if st == nil {
		st = &PythonStats{pool: p, stops: map[string]uint64{}, runs: map[string]uint64{}}
		p.stats[collector] = st
	}
	return st
}

// Stats returns the statistics kept under a collector's name, creating them
// if there are none. The caller must know that the collector of that name is
// the one a run belongs to. A name alone does not say that, since a reload
// may have removed the collector and another may have brought one back. The
// exporter asks while it holds what a reload retires a collector's
// statistics under, for a trip whose collector has existed since the trip
// read it (exporter/pythonstats.go), and hands them to the trip's runs
// (WithScriptTimer). A run that is handed none asks by its collector's name
// when it begins, as every run did.
func (p *PythonPool) Stats(collector string) *PythonStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.statsLocked(collector)
}

// Departed returns the statistics of a run whose collector a reload removed
// before the run took any. They are retired from the start, so what the run
// counts is shown under no collector, leaves nothing under the collector's
// name, and is counted for the pool as a whole.
func (p *PythonPool) Departed() *PythonStats { return &p.departed }

// Retire drops the statistics kept under the names of collectors a reload
// removed. They are no longer shown, a collector added again under one of
// the names starts from zero, and nothing is kept for a name that does not
// come back. What they had counted stays counted for the pool as a whole.
// So does what the runs and workers still holding them count from now on
// (a run that waits for a worker, runs its script or ends, and a worker
// stopped when its run ends): under no collector's name.
//
// No idle worker outlives its statistics. Workers idle now are stopped
// here, for the reload that removed their collector (pythonStopReload),
// unless the reload already stopped them (Retain, which the configuration
// manager calls before the exporter retires anything): a run of the removed
// collector may have left one since. A busy worker is stopped when its run
// ends (release).
func (p *PythonPool) Retire(collectors map[string]bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	retired := false
	for name := range collectors {
		st := p.stats[name]
		if st == nil {
			continue
		}
		delete(p.stats, name)
		st.retired, retired = true, true
		p.departed.starting += st.starting
		p.departed.busy += st.busy
		p.departed.starts += st.starts
		p.departed.startFailures += st.startFailures
		for reason, n := range st.stops {
			p.departed.stops[reason] += n
		}
		for outcome, n := range st.runs {
			p.departed.runs[outcome] += n
		}
	}
	if retired {
		p.stopRetiredLocked()
	}
}

// stopRetiredLocked stops the idle workers whose statistics are retired; mu
// is held.
func (p *PythonPool) stopRetiredLocked() {
	for key, workers := range p.idle {
		kept := workers[:0]
		for _, worker := range workers {
			if worker.stats.retired {
				p.stopLocked(worker)
				p.departed.stops[pythonStopReload]++
				continue
			}
			kept = append(kept, worker)
		}
		if len(kept) == 0 {
			delete(p.idle, key)
		} else {
			p.idle[key] = kept
		}
	}
}

// StatsKept is how many collectors the pool keeps statistics for. It is for
// tests, which hold it to the collectors there are: the names a reload
// removed must not add up.
func (p *PythonPool) StatsKept() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.stats)
}

// countedLocked is where what a run or a worker of st counts is counted: in
// st, and in the pool's departed once st is retired; mu is held.
func (p *PythonPool) countedLocked(st *PythonStats) *PythonStats {
	if st.retired {
		return &p.departed
	}
	return st
}

// statsOf returns the statistics a run of collector counts in: carried (the
// ones its trip was handed) when they belong to this pool, and otherwise the
// ones kept under the collector's name. A test may have put another pool in
// place since a trip was handed its own (IsolatePythonWorkers).
func (p *PythonPool) statsOf(carried *PythonStats, collector string) *PythonStats {
	if carried != nil && carried.pool == p {
		return carried
	}
	return p.Stats(collector)
}

// recordRun counts how a run ended, in the statistics the run took when it
// began. The pool cannot tell a script's own error from a successful answer,
// so the caller, which reads the answer, records it.
func (p *PythonPool) recordRun(st *PythonStats, outcome string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.countedLocked(st).runs[outcome]++
}

// run sends one request to a worker for spec and returns its answer line and
// how long the script ran, without starting a worker or handing it the
// request. A pooled worker that turns out to have died while idle, before it
// took the request, is replaced by another, so its death fails no scrape. A
// just-started worker that dies is the failure it looks like.
func (p *PythonPool) run(ctx context.Context, spec pythonSpec, payload []byte, timeout time.Duration) ([]byte, time.Duration, error) {
	for {
		worker, reused, err := p.acquire(ctx, spec)
		if err != nil {
			return nil, 0, err
		}
		line, ran, err := worker.call(ctx, payload, timeout)
		if err == nil {
			// For a caller that asked (WithMemoryMeasured): read while
			// the worker is this run's, before another may be handed it.
			if peak, asked := ctx.Value(workerPeakKey{}).(*int64); asked {
				*peak = workerPeakBytes(worker.cmd.Process.Pid)
			}
			p.release(spec, worker)
			return line, ran, nil
		}
		p.discard(worker, stopReason(err))
		if gone := (pythonWorkerGone{}); reused && errors.As(err, &gone) {
			continue
		}
		return nil, ran, err
	}
}

// workerPeakKey is the key a context holds, for run, where to write the
// most address space the worker that answered has had.
type workerPeakKey struct{}

func stopReason(err error) string {
	switch {
	case errors.Is(err, errPythonTimeout):
		return pythonStopTimeout
	case errors.As(err, &pythonDeadlineError{}):
		return pythonStopDeadline
	case errors.Is(err, errPythonOutputTooLarge):
		return pythonStopOutputLimit
	case errors.Is(err, context.Canceled):
		return pythonStopCancelled
	}
	return pythonStopCrash
}

// discard stops a busy worker and counts why.
func (p *PythonPool) discard(worker *pythonWorker, reason string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stopLocked(worker)
	st := p.countedLocked(worker.stats)
	st.busy--
	st.stops[reason]++
	p.unbusyLocked(worker.key)
}

// unbusyLocked counts a worker of key as no longer busy; mu is held.
func (p *PythonPool) unbusyLocked(key string) {
	p.busy[key]--
	if p.busy[key] <= 0 {
		delete(p.busy, key)
		delete(p.obsolete, key)
	}
}

// acquire gives a worker for spec: an idle one from the pool (reused then
// says so) or one it starts. The run counts in spec's statistics (the
// collector's by name, for a run that names none), and so does its worker:
// an idle worker belongs to the script and to the statistics its starting
// run counted its start in. Workers are kept by a key that carries the
// collector's name, and a name does not say whose a worker is once a reload
// has removed a collector and another has brought one back under it. A run
// of the re-added collector is not given a worker the removed collector
// started, whose stop its series would then count with no start. A
// still-running run of the removed collector, whose statistics are retired,
// is not given one the re-added collector started, which would leave that
// one's series with its stop never counted. Such a run finds no idle worker,
// since none outlives its statistics idle (Retire, release), and starts one,
// under the pool's limit like any other.
func (p *PythonPool) acquire(ctx context.Context, spec pythonSpec) (*pythonWorker, bool, error) {
	key := spec.key()
	p.mu.Lock()
	st := spec.stats
	if st == nil {
		st = p.statsLocked(spec.Collector)
	}
	p.reapLocked(time.Now())
	woken := false
	for {
		var worker *pythonWorker
		idle := p.idle[key]
		for i := len(idle) - 1; i >= 0; i-- {
			// The one that went idle last, which is the last of them
			// wherever the script's workers are all of one collector's
			// statistics, as they are while the name has had one collector.
			if idle[i].stats == st {
				worker = idle[i]
				p.idle[key] = append(idle[:i], idle[i+1:]...)
				break
			}
		}
		if worker != nil && worker.gone() {
			// It died while it was idle: stopped and counted as the crash
			// it was, and the next one, or a new one, serves the run.
			p.stopLocked(worker)
			p.countedLocked(worker.stats).stops[pythonStopCrash]++
			continue
		}
		if worker != nil {
			p.countedLocked(st).busy++
			p.busy[key]++
			p.mu.Unlock()
			return worker, true, nil
		}
		if p.maxWorkers <= 0 || p.live < p.maxWorkers || p.evictIdleLocked() {
			break
		}
		// Every worker the limit allows is starting or busy, so wait in line for
		// one to finish, within the run's own deadline. A woken waiter that still
		// finds none, because a run that never waited took it first, keeps its
		// place at the head of the line.
		wake := make(chan struct{})
		if woken {
			p.waiting = append([]chan struct{}{wake}, p.waiting...)
		} else {
			p.waiting = append(p.waiting, wake)
		}
		p.mu.Unlock()
		select {
		case <-wake:
			woken = true
		case <-ctx.Done():
			p.mu.Lock()
			select {
			case <-wake:
				// Woken as it gave up: the wake goes to the next in line.
				p.notifyLocked()
			default:
				p.waiting = slices.DeleteFunc(p.waiting, func(c chan struct{}) bool { return c == wake })
			}
			limit := p.maxWorkers
			p.mu.Unlock()
			return nil, false, fmt.Errorf("the exporter already runs %d Python workers, its --python.max-workers, and none was free in time: %w", limit, ctx.Err())
		}
		p.mu.Lock()
	}
	p.live++
	p.countedLocked(st).starting++
	p.mu.Unlock()

	p.started.Add(1)
	worker, err := p.start(ctx, spec)
	p.mu.Lock()
	defer p.mu.Unlock()
	// A reload may have retired the statistics while the worker started.
	counted := p.countedLocked(st)
	counted.starting--
	if err != nil {
		p.live--
		p.notifyLocked()
		counted.startFailures++
		return nil, false, err
	}
	worker.stats = st
	counted.starts++
	counted.busy++
	p.busy[key]++
	return worker, false, nil
}

// evictIdleLocked stops the idle worker unused for longest, of whatever
// script, to make room under --python.max-workers, and says whether there
// was one; mu is held.
func (p *PythonPool) evictIdleLocked() bool {
	var oldestKey string
	oldest := -1
	for key, workers := range p.idle {
		for i, worker := range workers {
			if oldest < 0 || worker.idleSince.Before(p.idle[oldestKey][oldest].idleSince) {
				oldestKey, oldest = key, i
			}
		}
	}
	if oldest < 0 {
		return false
	}
	workers := p.idle[oldestKey]
	worker := workers[oldest]
	workers = append(workers[:oldest], workers[oldest+1:]...)
	if len(workers) == 0 {
		delete(p.idle, oldestKey)
	} else {
		p.idle[oldestKey] = workers
	}
	p.stopLocked(worker)
	p.countedLocked(worker.stats).stops[pythonStopEvicted]++
	return true
}

func (p *PythonPool) release(spec pythonSpec, worker *pythonWorker) {
	worker.runs++
	if worker.runs >= pythonWorkerMaxRuns {
		p.discard(worker, pythonStopRetired)
		return
	}
	key := spec.key()
	p.mu.Lock()
	defer p.mu.Unlock()
	st := p.countedLocked(worker.stats)
	st.busy--
	obsolete := p.obsolete[key]
	p.unbusyLocked(key)
	if p.closed {
		p.stopLocked(worker)
		return
	}
	if obsolete || worker.stats.retired {
		// A reload removed or changed this script while it ran, or removed the
		// collector the worker was started for, whose statistics are retired.
		// The script may be in use again by a collector added again under the
		// name, and the worker does not belong to that one. So a run of a
		// removed collector that began late, when its script was no longer in
		// use, leaves no worker idle either. The stop is the reload's, counted
		// for the pool alone.
		p.stopLocked(worker)
		st.stops[pythonStopReload]++
		return
	}
	if len(p.idle[key]) >= p.maxIdle {
		p.stopLocked(worker)
		st.stops[pythonStopSurplus]++
		return
	}
	worker.idleSince = time.Now()
	p.idle[key] = append(p.idle[key], worker)
	p.notifyLocked()
}

// reapLocked stops workers idle for longer than the idle timeout, which also
// retires the workers of a script a reload replaced.
func (p *PythonPool) reapLocked(now time.Time) {
	for key, workers := range p.idle {
		kept := workers[:0]
		for _, worker := range workers {
			if now.Sub(worker.idleSince) > p.idleTimeout {
				p.stopLocked(worker)
				p.countedLocked(worker.stats).stops[pythonStopIdle]++
				continue
			}
			kept = append(kept, worker)
		}
		if len(kept) == 0 {
			delete(p.idle, key)
		} else {
			p.idle[key] = kept
		}
	}
}

// shutdown stops the pool's idle workers and keeps no more; a worker still
// busy stops when it finishes.
func (p *PythonPool) shutdown() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	for key, workers := range p.idle {
		for _, worker := range workers {
			p.stopLocked(worker)
		}
		delete(p.idle, key)
	}
}

// reapIdle stops the workers idle for longer than the idle timeout.
func (p *PythonPool) reapIdle(now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reapLocked(now)
}

// ReapLoop stops idle workers on a timer until ctx ends, so they are stopped
// even when nothing asks for a worker any more.
func (p *PythonPool) ReapLoop(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			p.reapIdle(now)
		}
	}
}

// Retain makes keys the scripts in use: idle workers of any other are stopped
// at once, and busy ones when they finish.
func (p *PythonPool) Retain(keys map[string]bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for key := range keys {
		delete(p.obsolete, key)
	}
	for key, count := range p.busy {
		if count > 0 && !keys[key] {
			p.obsolete[key] = true
		}
	}
	for key, workers := range p.idle {
		if keys[key] {
			continue
		}
		for _, worker := range workers {
			p.stopLocked(worker)
			p.countedLocked(worker.stats).stops[pythonStopReload]++
		}
		delete(p.idle, key)
	}
}

// PythonWorkerKeys are the worker keys a configuration uses.
func PythonWorkerKeys(pythonPath string, c *model.Config) map[string]bool {
	keys := map[string]bool{}
	for i := range c.Collectors {
		x := &c.Collectors[i]
		if x.Transform.Type == "python" || x.Transform.PreScript != "" {
			path := pythonPath
			if path == "" {
				path = "python3"
			}
			keys[pythonWorkerSpec(path, x).key()] = true
		}
	}
	return keys
}

// pythonWorkerSnapshot is one collector's worker statistics at a moment.
type pythonWorkerSnapshot struct {
	Starting, Idle, Busy int
	// Waiting is the runs waiting for a worker, pool-wide only.
	Waiting               int
	Starts, StartFailures uint64
	Stops, Runs           map[string]uint64
}

// Snapshot copies the statistics kept under a collector's name and counts
// the idle workers that count in them. A name with nothing kept under it has
// counted nothing, and asking creates nothing under it: a reader may name a
// collector a reload has just removed.
func (p *PythonPool) Snapshot(collector string) pythonWorkerSnapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.snapshotLocked(p.stats[collector])
}

// Kept returns the statistics kept under a collector's name, or nil when
// there are none. It is for readers, and asking creates none. Like Stats, it
// is for callers that know the collector of that name is the one they mean
// (exporter/pythonstats.go).
func (p *PythonPool) Kept(collector string) *PythonStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stats[collector]
}

// SnapshotOf is Snapshot for statistics a reader holds (Kept). The counts are
// read from them, whatever is kept under the collector's name by now, so a
// reader shows the counts of the collector it means. If they were retired
// after the reader took them, they are what they were then. If nil, or from
// another pool, they have counted nothing.
func (p *PythonPool) SnapshotOf(st *PythonStats) pythonWorkerSnapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	if st != nil && st.pool != p {
		st = nil
	}
	return p.snapshotLocked(st)
}

// snapshotLocked copies st and counts the idle workers that count in them;
// nil have counted nothing. mu is held.
func (p *PythonPool) snapshotLocked(st *PythonStats) pythonWorkerSnapshot {
	out := pythonWorkerSnapshot{Stops: map[string]uint64{}, Runs: map[string]uint64{}}
	if st == nil {
		return out
	}
	out.Starting, out.Busy, out.Starts, out.StartFailures = st.starting, st.busy, st.starts, st.startFailures
	for reason, n := range st.stops {
		out.Stops[reason] = n
	}
	for outcome, n := range st.runs {
		out.Runs[outcome] = n
	}
	for _, workers := range p.idle {
		for _, worker := range workers {
			if worker.stats == st {
				out.Idle++
			}
		}
	}
	return out
}

// PoolSnapshot sums the statistics of every collector the pool has served,
// including collectors a reload has since removed, whose counts the pool
// keeps together (departed), so its counters never go backwards.
func (p *PythonPool) PoolSnapshot() pythonWorkerSnapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := pythonWorkerSnapshot{Stops: map[string]uint64{}, Runs: map[string]uint64{}}
	out.Waiting = len(p.waiting)
	sum := func(st *PythonStats) {
		out.Starting += st.starting
		out.Busy += st.busy
		out.Starts += st.starts
		out.StartFailures += st.startFailures
		for reason, n := range st.stops {
			out.Stops[reason] += n
		}
		for outcome, n := range st.runs {
			out.Runs[outcome] += n
		}
	}
	for _, st := range p.stats {
		sum(st)
	}
	sum(&p.departed)
	for _, workers := range p.idle {
		out.Idle += len(workers)
	}
	return out
}

type pythonLine struct {
	data []byte
	err  error
}

type pythonWorker struct {
	collector string
	key       string
	cmd       *exec.Cmd
	requests  *os.File
	lines     chan pythonLine
	// exited is closed when the worker's process has ended.
	exited    chan struct{}
	stderr    *tailBuffer
	runs      int
	idleSince time.Time
	stopOnce  sync.Once
	// maxMemory is the worker's limits.max_script_memory, 0 for none.
	maxMemory int64
	// stats are the statistics the worker counts in: those of the run that
	// started it, which do not change while it lives. The pool sets them.
	stats *PythonStats
}

func startPythonWorker(ctx context.Context, spec pythonSpec) (*pythonWorker, error) {
	return startPythonWorkerRunning(ctx, spec, pythonWorkerLauncher)
}

// startPythonWorkerRunning starts a worker that runs launcher, which is
// pythonWorkerLauncher but in the tests that compare it with what it was.
func startPythonWorkerRunning(ctx context.Context, spec pythonSpec, launcher string) (*pythonWorker, error) {
	modules, err := json.Marshal(append([]string{}, spec.Modules...))
	if err != nil {
		return nil, err
	}
	requestRead, requestWrite, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	answerRead, answerWrite, err := os.Pipe()
	if err != nil {
		closeFiles(requestRead, requestWrite)
		return nil, err
	}
	// The worker outlives the scrape that starts it, so it must not be tied to
	// that scrape's context; stop() ends it. -B: the importer never writes
	// bytecode caches. Where a module's cache is missing or stale and its
	// directory is writable, it would otherwise try to write one through the
	// sandboxed _io.FileIO, whose refusal it does not expect, and the import
	// would fail. The worker is told how deep a decoded value nests, which is
	// how deep it writes what a pre-script leaves in data (deep_check); the
	// depth is stated once, with the decoders. It is also told how long an
	// answer may be, limits.max_output_bytes. It does not write an answer that
	// a list or a dict appears in so many times over that it is longer
	// (weigh), nor one whose strings make it longer (with its dicts' string
	// keys, where it looks at those), each counted as often as it is written,
	// nor a script's error, which it cuts to what is shown of one (failed).
	// The exporter measures the line it reads, as it did.
	cmd := exec.CommandContext(context.WithoutCancel(ctx), spec.Path, "-I", "-B", "-c", launcher, string(modules), strconv.FormatInt(spec.MaxMemory, 10), strconv.Itoa(decode.MaxDepth), strconv.Itoa(spec.MaxOutput)) // #nosec G204 -- the interpreter is the operator's --python.path
	cmd.ExtraFiles = []*os.File{requestRead, answerWrite}                                                                                                                                                              // descriptors 3 and 4
	cmd.Env = pythonWorkerEnvironment(os.Environ())
	stderr := &tailBuffer{max: pythonStderrTail}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		closeFiles(requestRead, requestWrite, answerRead, answerWrite)
		return nil, err
	}
	// The child holds its own copies of these ends.
	closeFiles(requestRead, answerWrite)

	worker := &pythonWorker{collector: spec.Collector, key: spec.key(), cmd: cmd, requests: requestWrite, lines: make(chan pythonLine, 1), exited: make(chan struct{}), stderr: stderr, maxMemory: spec.MaxMemory}
	go worker.readAnswers(answerRead, spec.MaxOutput)
	go func() {
		_ = cmd.Wait()
		close(worker.exited)
	}()

	// The pool's limit, which is pythonStartupTimeout but in a test.
	limit := time.Duration(PythonWorkers().startTimeout.Load())
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case line, ok := <-worker.lines:
		switch {
		case !ok:
			return nil, worker.startEnded(ctx, timer.C)
		case line.err != nil:
			worker.stop()
			return nil, fmt.Errorf("the interpreter did not start: %w", worker.describe(line.err, ""))
		case !strings.Contains(string(line.data), `"ready": true`):
			// It answered, and is running: what it is stopped for is the
			// answer, which the exporter's worker never gives.
			worker.stop()
			return nil, worker.startFailure(model.Errorf("the interpreter did not start: its first answer was %s, not that it is ready, so it was stopped; --python.path must name a Python 3 interpreter that runs the exporter's worker", model.Quoted(line.data)))
		}
		return worker, nil
	case <-timer.C:
		return nil, worker.startOverran(limit)
	case <-ctx.Done():
		worker.stop()
		return nil, ctx.Err()
	}
}

// startEnded stops a worker whose answers ended before it said it was
// ready, and returns why its start failed: it exited. The reason is on its
// stderr, which is complete only once the process has been waited for. So it
// waits for that, until overrun (the start's own limit) or the scrape's end.
func (w *pythonWorker) startEnded(ctx context.Context, overrun <-chan time.Time) error {
	w.stop()
	select {
	case <-w.exited:
	case <-overrun:
	case <-ctx.Done():
	}
	return fmt.Errorf("the interpreter did not start: %w", w.describe(nil, ""))
}

// startOverran stops a worker that has not said it is ready within limit,
// and returns why its start failed. That reason states what was true when
// the limit ran out, so it is asked before the worker is stopped. Once
// stopped, every worker has exited, and an operator told so about one that
// was only slow would look for a crash that did not happen.
func (w *pythonWorker) startOverran(limit time.Duration) error {
	defer w.stop()
	select {
	case <-w.exited:
		return fmt.Errorf("the interpreter did not start within %s: %w", limit, w.describe(nil, ""))
	default:
	}
	return w.startFailure(fmt.Errorf("the interpreter did not start within %s: it was still running and had not said it was ready, so it was stopped; it did not crash: look at how busy the machine is and at how long the libraries the collector declares take to import", limit))
}

// startFailure returns err, the failure of a start that ended with the
// interpreter still running, with what the interpreter had written to
// stderr by then. How much that is depends on when it was stopped, so the
// failure is recognised without it (model.SameFailureText). A start that is
// too slow on every scrape is one failure to the log, however far each got.
func (w *pythonWorker) startFailure(err error) error {
	tail := strings.TrimSpace(w.stderr.String())
	if tail == "" {
		return err
	}
	const written = "; it had written to stderr: "
	// What it wrote is the operator's, as describe says.
	return model.WithOperatorDetail(
		model.SameFailureAs(fmt.Errorf("%w%s%s", err, written, shownStderr(tail)), model.SameFailureText(err)+written+model.MovingMark),
		model.CallerText(err)+"; what it had written to stderr is in the exporter's log")
}

// pythonWorkerEnvironment is the environment a worker starts in: the
// exporter's own, plus MALLOC_ARENA_MAX=1 unless the operator has set that
// variable, in which case the operator's value stands.
//
// glibc gives a second thread its own malloc arena, and reserves 64 MiB of
// address space for it, used or not. A worker has a second thread (the one
// that watches its parent), and limits.max_script_memory bounds its address
// space. Without the variable, a ready worker holds about 82 MiB where its
// interpreter needs 17, and the difference is taken from what the limit
// leaves the script. With one arena both threads allocate from the same
// heap. Other C libraries and systems ignore the variable.
func pythonWorkerEnvironment(environ []string) []string {
	for _, entry := range environ {
		if strings.HasPrefix(entry, pythonArenaVariable+"=") {
			return environ
		}
	}
	return append(environ[:len(environ):len(environ)], pythonArenaVariable+"=1")
}

// pythonArenaVariable is the variable glibc reads the greatest number of
// malloc arenas from.
const pythonArenaVariable = "MALLOC_ARENA_MAX"

// readAnswers turns the answer stream into lines until the worker exits or
// writes a line longer than the output limit.
func (w *pythonWorker) readAnswers(answers *os.File, maxOutput int) {
	defer close(w.lines)
	defer closeFiles(answers)
	scanner := bufio.NewScanner(answers)
	scanner.Buffer(make([]byte, 0, min(4096, maxOutput+1)), maxOutput+1)
	for scanner.Scan() {
		w.lines <- pythonLine{data: append([]byte(nil), scanner.Bytes()...)}
	}
	if errors.Is(scanner.Err(), bufio.ErrTooLong) {
		w.lines <- pythonLine{err: errPythonOutputTooLarge}
	}
}

// gone reports, without waiting, whether an idle worker can no longer serve:
// its process has ended, or its answers have, or it wrote a line nobody asked
// for, after which its answers cannot be told from one another.
func (w *pythonWorker) gone() bool {
	select {
	case <-w.exited:
		return true
	case <-w.lines:
		return true
	default:
		return false
	}
}

// call runs one request in the worker, and returns its answer line and how
// long the script ran.
//
// The request is handed over first: written, then read and parsed by the
// worker, which then says it has it (pythonRequestTaken). That takes as long
// as the response is large, so it is bounded by the probe's deadline, or by
// pythonHandoverTimeout when that comes first. It is not bounded by timeout
// (limits.script_timeout), whose clock starts when the worker has the
// request, so a trivial script given a large response does not time out. A
// worker that turns out dead before it has the request fails with
// pythonWorkerGone.
//
// What ends the wait for the answer tells what the run failed of:
//   - the script's own time: errPythonTimeout;
//   - the probe's deadline, where that comes first: a pythonDeadlineError;
//   - the probe being abandoned: the context's error.
func (w *pythonWorker) call(ctx context.Context, payload []byte, timeout time.Duration) ([]byte, time.Duration, error) {
	handover := time.Now().Add(pythonHandoverTimeout)
	probeDeadline, hasDeadline := ctx.Deadline()
	if hasDeadline && probeDeadline.Before(handover) {
		handover = probeDeadline
	}
	notTaken := func() error {
		if hasDeadline && !handover.Before(probeDeadline) {
			return pythonDeadlineError{}
		}
		return fmt.Errorf("the worker did not take the request within %s", pythonHandoverTimeout)
	}
	_ = w.requests.SetWriteDeadline(handover)
	for _, part := range [][]byte{payload, {'\n'}} {
		if _, err := w.requests.Write(part); err != nil {
			if errors.Is(err, os.ErrDeadlineExceeded) {
				return nil, 0, notTaken()
			}
			return nil, 0, pythonWorkerGone{err: w.describe(err, "")}
		}
	}
	taken := time.NewTimer(time.Until(handover))
	defer taken.Stop()
	select {
	case line, ok := <-w.lines:
		switch {
		case !ok:
			return nil, 0, pythonWorkerGone{err: w.describe(nil, w.memoryHint())}
		case line.err != nil:
			return nil, 0, line.err
		case string(line.data) != pythonRequestTaken:
			// The worker could not read the request, and says why.
			return line.data, 0, nil
		}
	case <-taken.C:
		return nil, 0, notTaken()
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, 0, pythonDeadlineError{}
		}
		return nil, 0, ctx.Err()
	}

	// The script runs. Its own time ends it unless the probe's deadline
	// comes first, which then is what ended it.
	started := time.Now()
	var overrun <-chan time.Time
	if !hasDeadline || !probeDeadline.Before(started.Add(timeout)) {
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		overrun = timer.C
	}
	select {
	case line, ok := <-w.lines:
		ran := time.Since(started)
		if !ok {
			return nil, ran, w.describe(nil, w.memoryHint())
		}
		if line.err != nil {
			return nil, ran, line.err
		}
		return line.data, ran, nil
	case <-overrun:
		return nil, time.Since(started), errPythonTimeout
	case <-ctx.Done():
		ran := time.Since(started)
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, ran, pythonDeadlineError{started: true, ran: ran}
		}
		return nil, ran, ctx.Err()
	}
}

// describe explains why a worker failed, followed by hint and the end of
// what it wrote to stderr, which is where CPython reports a crash or a
// failed start. What it wrote is for the operator only: a script may print
// the data there, and a library may quote it in a warning. So a probe's
// caller is only told that it is in the exporter's log.
func (w *pythonWorker) describe(err error, hint string) error {
	message := "the interpreter exited"
	if err != nil {
		message = err.Error()
	}
	tail := strings.TrimSpace(w.stderr.String())
	if tail == "" {
		return errors.New(message + hint)
	}
	return model.WithOperatorDetail(errors.New(message+": "+shownStderr(tail)+hint), message+hint+"; what it wrote to stderr is in the exporter's log")
}

// memoryHint says, for a worker that died mid-run under a memory limit,
// that the limit may be the cause. A C library such as lxml that cannot
// allocate may end the interpreter instead of raising a MemoryError the
// script would report.
func (w *pythonWorker) memoryHint() string {
	if w.maxMemory <= 0 {
		return ""
	}
	return fmt.Sprintf(" (the worker runs under limits.max_script_memory, %d bytes; a library that runs out of memory can end the interpreter rather than raise MemoryError, so raise the limit if the script needs more)", w.maxMemory)
}

func (w *pythonWorker) stop() {
	w.stopOnce.Do(func() {
		closeFiles(w.requests)
		if w.cmd.Process != nil {
			_ = w.cmd.Process.Kill()
		}
	})
}

// closeFiles closes pipe ends whose close cannot usefully fail: each is
// either already handed to the child or being abandoned with the worker.
func closeFiles(files ...*os.File) {
	for _, f := range files {
		_ = f.Close()
	}
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.max {
		b.buf = append([]byte(nil), b.buf[len(b.buf)-b.max:]...)
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

// pythonWorkerLauncher is the worker, pythonworker.py, which python3 -c
// runs. It opens its request and answer descriptors and preloads the
// declared libraries, then installs the sandbox — blocked modules, disabled
// process, file and descriptor functions — and only then answers that it is
// ready. Each request runs the script in fresh
// globals holding the same names scripts have always had, with stdout and
// stderr captured, and answers with the metrics, the data or the error.
//
//go:embed pythonworker.py
var pythonWorkerLauncher string
