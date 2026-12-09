// Package mongotest is a stand-in MongoDB server for the mongodb request
// type's tests: it answers OP_MSG commands on a TCP port of 127.0.0.1 —
// hello or isMaster, buildInfo, saslStart and saslContinue with SCRAM-SHA-1
// and SCRAM-SHA-256, serverStatus, replSetGetStatus, listDatabases, dbStats,
// listCollections, aggregate with $collStats, getMore and killCursors — from what a test
// sets, as a server with or without users, roles and a replica set does.
package mongotest

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5" //nolint:gosec // SCRAM-SHA-1 on MongoDB hashes the password with MD5 first
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // SCRAM-SHA-1 is SHA-1
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"math"
	"net"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Database is a database of the server: its size and its dbStats, and its
// collections, each with its $collStats storageStats.
type Database struct {
	Name        string
	SizeOnDisk  int64
	Stats       map[string]any
	Collections map[string]map[string]any
	// Views are names listCollections lists as views.
	Views []string
}

// Server is a stand-in MongoDB server. A test sets its fields before it is
// asked, or within Edit.
type Server struct {
	mu   sync.Mutex
	Addr string
	// Users are the users of database admin and their passwords; with any,
	// every command but hello, isMaster, buildInfo and the login's needs a
	// login. Mechanisms are the SCRAM mechanisms they have, both when empty.
	Users      map[string]string
	Mechanisms []string
	// NoHello answers hello as a server before 4.4.2 does: no such command.
	NoHello bool
	// Hello is hello's answer beside ok, Version buildInfo's version,
	// ServerStatus serverStatus's and ReplSet replSetGetStatus's, nil for a
	// server outside a replica set.
	Hello        map[string]any
	Version      string
	ServerStatus map[string]any
	ReplSet      map[string]any
	Databases    []Database
	// Batch is how many documents a cursor's batch holds, all when 0.
	Batch int
	// Refuse answers a command, by its name, with error 13, Unauthorized.
	Refuse map[string]bool
	// Checksum appends a CRC-32C to each answer, flagged, as a server may.
	Checksum bool
	// EmptyExchange ends a login with an empty saslContinue, as a server
	// before 4.4 does, whatever skipEmptyExchange asks.
	EmptyExchange bool

	asked []string
	ln    net.Listener
}

// Start starts a server without users, closed when the test ends.
func Start(t *testing.T) *Server {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{
		Addr: ln.Addr().String(), ln: ln, Version: "7.0.14",
		Hello:        map[string]any{"isWritablePrimary": true, "maxWireVersion": int32(21)},
		ServerStatus: map[string]any{"host": "db1", "uptime": 3600.0, "connections": map[string]any{"current": int32(5), "available": int32(814)}},
		Refuse:       map[string]bool{},
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(conn)
		}
	}()
	return s
}

// Edit changes the server under its lock.
func (s *Server) Edit(edit func(*Server)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	edit(s)
}

// Asked is the commands asked so far, by name, in order.
func (s *Server) Asked() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.asked)
}

// session is a connection's login and its cursors.
type session struct {
	authenticated bool
	scram         *scramServer
	cursors       map[int64][]any
	nextCursor    int64
}

func (s *Server) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	sess := &session{cursors: map[int64][]any{}}
	for {
		var head [16]byte
		if _, err := io.ReadFull(conn, head[:]); err != nil {
			return
		}
		size := binary.LittleEndian.Uint32(head[:])
		if size < 21 || size > 48_000_000 || binary.LittleEndian.Uint32(head[12:]) != 2013 {
			return
		}
		rest := make([]byte, size-16)
		if _, err := io.ReadFull(conn, rest); err != nil || rest[4] != 0 {
			return
		}
		cmd, err := decode(rest[5:])
		if err != nil || len(cmd) == 0 {
			return
		}
		s.mu.Lock()
		answer := s.answer(sess, cmd)
		checksum := s.Checksum
		s.mu.Unlock()
		body := encode(answer)
		out := make([]byte, 16, 16+5+len(body)+4)
		binary.LittleEndian.PutUint32(out[8:], binary.LittleEndian.Uint32(head[4:]))
		binary.LittleEndian.PutUint32(out[12:], 2013)
		flags := uint32(0)
		if checksum {
			flags = 1
		}
		out = append(binary.LittleEndian.AppendUint32(out, flags), 0)
		out = append(out, body...)
		if checksum {
			out = append(out, 0, 0, 0, 0)
		}
		binary.LittleEndian.PutUint32(out, uint32(len(out))) //nolint:gosec // a small answer
		if _, err := conn.Write(out); err != nil {
			return
		}
	}
}

// failure is an answer of ok: 0.
func failure(code int32, name, message string) map[string]any {
	return map[string]any{"ok": 0.0, "code": code, "codeName": name, "errmsg": message}
}

func (s *Server) answer(sess *session, cmd []elem) map[string]any {
	name, args := cmd[0].key, map[string]any{}
	for _, e := range cmd {
		args[e.key] = e.value
	}
	db, _ := args["$db"].(string)
	s.asked = append(s.asked, name)
	ok := func(answer map[string]any) map[string]any {
		answer["ok"] = 1.0
		// What a replica set's answers carry, which the type takes out.
		answer["$clusterTime"] = map[string]any{"clusterTime": int64(1)}
		return answer
	}
	switch name {
	case "hello", "isMaster":
		if name == "hello" && s.NoHello {
			return failure(59, "CommandNotFound", "no such command: 'hello'")
		}
		answer := map[string]any{}
		for k, v := range s.Hello {
			answer[k] = v
		}
		return ok(answer)
	case "buildInfo":
		return ok(map[string]any{"version": s.Version})
	case "saslStart", "saslContinue":
		return s.sasl(sess, name, args, db)
	}
	if len(s.Users) > 0 && !sess.authenticated {
		return failure(13, "Unauthorized", fmt.Sprintf("command %s requires authentication", name))
	}
	if s.Refuse[name] {
		return failure(13, "Unauthorized", fmt.Sprintf("not authorized on %s to execute command { %s: 1 }", db, name))
	}
	switch name {
	case "serverStatus":
		return ok(clone(s.ServerStatus))
	case "replSetGetStatus":
		if s.ReplSet == nil {
			return failure(76, "NoReplicationEnabled", "not running with --replSet")
		}
		return ok(clone(s.ReplSet))
	case "listDatabases":
		list := []any{}
		for _, d := range s.Databases {
			list = append(list, map[string]any{"name": d.Name, "sizeOnDisk": d.SizeOnDisk, "empty": d.SizeOnDisk == 0})
		}
		return ok(map[string]any{"databases": list})
	case "dbStats":
		for _, d := range s.Databases {
			if d.Name == db {
				stats := clone(d.Stats)
				stats["db"] = db
				return ok(stats)
			}
		}
		return ok(map[string]any{"db": db, "collections": int32(0)})
	case "listCollections":
		var names []any
		for _, d := range s.Databases {
			if d.Name != db {
				continue
			}
			collections := make([]string, 0, len(d.Collections))
			for c := range d.Collections {
				collections = append(collections, c)
			}
			sort.Strings(collections)
			for _, c := range collections {
				names = append(names, map[string]any{"name": c, "type": "collection"})
			}
			if filter, _ := args["filter"].(map[string]any); filter["type"] != "collection" {
				for _, v := range d.Views {
					names = append(names, map[string]any{"name": v, "type": "view"})
				}
			}
		}
		return ok(s.open(sess, db+".$cmd.listCollections", names))
	case "aggregate":
		collection, _ := args["aggregate"].(string)
		for _, d := range s.Databases {
			if stats, found := d.Collections[collection]; found && d.Name == db {
				return ok(s.open(sess, db+"."+collection, []any{map[string]any{"ns": db + "." + collection, "storageStats": clone(stats)}}))
			}
		}
		return failure(26, "NamespaceNotFound", "ns does not exist")
	case "getMore":
		id, _ := args["getMore"].(int64)
		docs, found := sess.cursors[id]
		if !found {
			return failure(43, "CursorNotFound", "cursor id not found")
		}
		batch, rest := s.split(docs)
		if len(rest) == 0 {
			delete(sess.cursors, id)
			id = 0
		} else {
			sess.cursors[id] = rest
		}
		return ok(map[string]any{"cursor": map[string]any{"id": id, "ns": db, "nextBatch": batch}})
	case "killCursors":
		ids, _ := args["cursors"].([]any)
		var killed []any
		for _, id := range ids {
			if n, _ := id.(int64); sess.cursors[n] != nil {
				delete(sess.cursors, n)
				killed = append(killed, n)
			}
		}
		return ok(map[string]any{"cursorsKilled": killed})
	}
	return failure(59, "CommandNotFound", "no such command: '"+name+"'")
}

// open answers a cursor's first batch, keeping the rest for getMore.
func (s *Server) open(sess *session, ns string, docs []any) map[string]any {
	batch, rest := s.split(docs)
	id := int64(0)
	if len(rest) > 0 {
		sess.nextCursor++
		id = sess.nextCursor
		sess.cursors[id] = rest
	}
	return map[string]any{"cursor": map[string]any{"id": id, "ns": ns, "firstBatch": batch}}
}

func (s *Server) split(docs []any) ([]any, []any) {
	if docs == nil {
		docs = []any{}
	}
	if s.Batch == 0 || len(docs) <= s.Batch {
		return docs, nil
	}
	return docs[:s.Batch], docs[s.Batch:]
}

func clone(m map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

// scramServer is the server's side of a SCRAM login in progress.
type scramServer struct {
	mechanism  string
	hash       func() hash.Hash
	salted     []byte
	authPrefix string // the client's first message bare and the server's
	nonce      string
	// skip says saslStart asked skipEmptyExchange: the server ends the
	// login with its signature.
	skip bool
}

func (s *Server) sasl(sess *session, name string, args map[string]any, db string) map[string]any {
	payload, _ := args["payload"].([]byte)
	if name == "saslStart" {
		mechanism, _ := args["mechanism"].(string)
		mechanisms := s.Mechanisms
		if len(mechanisms) == 0 {
			mechanisms = []string{"SCRAM-SHA-1", "SCRAM-SHA-256"}
		}
		first := string(payload)
		bare, found := strings.CutPrefix(first, "n,,")
		fields := map[string]string{}
		for _, part := range strings.Split(bare, ",") {
			if k, v, ok := strings.Cut(part, "="); ok {
				fields[k] = v
			}
		}
		user := strings.NewReplacer("=2C", ",", "=3D", "=").Replace(fields["n"])
		password, known := s.Users[user]
		if !found || db != "admin" || !known || !slices.Contains(mechanisms, mechanism) {
			return failure(18, "AuthenticationFailed", "Authentication failed.")
		}
		h, secret := sha256.New, password
		if mechanism == "SCRAM-SHA-1" {
			digest := md5.Sum([]byte(user + ":mongo:" + password)) //nolint:gosec // as MongoDB stores it
			h, secret = sha1.New, hex.EncodeToString(digest[:])
		}
		salt := make([]byte, 16)
		_, _ = rand.Read(salt)
		salted, _ := pbkdf2.Key(h, secret, salt, 4096, h().Size())
		nonce := fields["r"] + "server-nonce"
		serverFirst := "r=" + nonce + ",s=" + base64.StdEncoding.EncodeToString(salt) + ",i=4096"
		sess.scram = &scramServer{mechanism: mechanism, hash: h, salted: salted, authPrefix: bare + "," + serverFirst, nonce: nonce}
		if options, ok := args["options"].(map[string]any); ok && !s.EmptyExchange {
			sess.scram.skip, _ = options["skipEmptyExchange"].(bool)
		}
		return map[string]any{"ok": 1.0, "conversationId": int32(1), "done": false, "payload": []byte(serverFirst)}
	}
	sc := sess.scram
	if sc == nil {
		return failure(17, "ProtocolError", "no SASL session state found")
	}
	if len(payload) == 0 {
		return map[string]any{"ok": 1.0, "conversationId": int32(1), "done": true, "payload": []byte{}}
	}
	final := string(payload)
	withoutProof, proof64, found := strings.Cut(final, ",p=")
	mac := func(key []byte, text string) []byte {
		m := hmac.New(sc.hash, key)
		m.Write([]byte(text))
		return m.Sum(nil)
	}
	authMessage := sc.authPrefix + "," + withoutProof
	clientKey := mac(sc.salted, "Client Key")
	stored := sc.hash()
	stored.Write(clientKey)
	want := mac(stored.Sum(nil), authMessage)
	for i := range want {
		want[i] ^= clientKey[i]
	}
	proof, _ := base64.StdEncoding.DecodeString(proof64)
	if !found || !hmac.Equal(proof, want) || withoutProof != "c=biws,r="+sc.nonce {
		return failure(18, "AuthenticationFailed", "Authentication failed.")
	}
	sess.authenticated = true
	signature := mac(mac(sc.salted, "Server Key"), authMessage)
	return map[string]any{"ok": 1.0, "conversationId": int32(1), "done": sc.skip, "payload": []byte("v=" + base64.StdEncoding.EncodeToString(signature))}
}

// elem is a document's element, in order.
type elem struct {
	key   string
	value any
}

// decode reads a command: its elements in order, documents within it into
// maps.
func decode(b []byte) ([]elem, error) {
	if len(b) < 5 || int(binary.LittleEndian.Uint32(b)) != len(b) {
		return nil, fmt.Errorf("a document of %d bytes", len(b))
	}
	var out []elem
	at := 4
	for at < len(b)-1 {
		kind := b[at]
		end := bytes.IndexByte(b[at+1:], 0)
		if end < 0 {
			return nil, errors.New("a name without its end")
		}
		key := string(b[at+1 : at+1+end])
		at += end + 2
		value, n, err := decodeValue(kind, b[at:])
		if err != nil {
			return nil, err
		}
		out = append(out, elem{key, value})
		at += n
	}
	return out, nil
}

func decodeValue(kind byte, b []byte) (any, int, error) {
	need := func(n int) error {
		if n > len(b) {
			return errors.New("a value cut short")
		}
		return nil
	}
	switch kind {
	case 0x01:
		if err := need(8); err != nil {
			return nil, 0, err
		}
		return math.Float64frombits(binary.LittleEndian.Uint64(b)), 8, nil
	case 0x02:
		n := int(binary.LittleEndian.Uint32(b))
		if err := need(4 + n); err != nil {
			return nil, 0, err
		}
		return string(b[4 : 4+n-1]), 4 + n, nil
	case 0x03, 0x04:
		n := int(binary.LittleEndian.Uint32(b))
		if err := need(n); err != nil {
			return nil, 0, err
		}
		elems, err := decode(b[:n])
		if err != nil {
			return nil, 0, err
		}
		if kind == 0x04 {
			array := []any{}
			for _, e := range elems {
				array = append(array, e.value)
			}
			return array, n, nil
		}
		m := map[string]any{}
		for _, e := range elems {
			m[e.key] = e.value
		}
		return m, n, nil
	case 0x05:
		n := int(binary.LittleEndian.Uint32(b))
		if err := need(5 + n); err != nil {
			return nil, 0, err
		}
		return append([]byte{}, b[5:5+n]...), 5 + n, nil
	case 0x08:
		return b[0] != 0, 1, nil
	case 0x0a:
		return nil, 0, nil
	case 0x10:
		return int32(binary.LittleEndian.Uint32(b)), 4, nil //nolint:gosec // the bits
	case 0x12:
		return int64(binary.LittleEndian.Uint64(b)), 8, nil //nolint:gosec // the bits
	}
	return nil, 0, fmt.Errorf("type %#02x", kind)
}

type (
	// Date is a BSON UTC datetime, its milliseconds since the epoch, as an
	// answer may hold one.
	Date int64
	// Timestamp is a BSON timestamp, its seconds and its ordinal.
	Timestamp struct{ T, I uint32 }
	// ObjectID is a BSON ObjectId.
	ObjectID [12]byte
)

// encode writes an answer, its keys sorted.
func encode(m map[string]any) []byte {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	b := make([]byte, 4)
	for _, k := range keys {
		b = appendValue(b, k, m[k])
	}
	b = append(b, 0)
	binary.LittleEndian.PutUint32(b, uint32(len(b))) //nolint:gosec // a small answer
	return b
}

func appendValue(b []byte, key string, v any) []byte {
	head := func(kind byte) []byte { return append(append(append(b, kind), key...), 0) }
	switch v := v.(type) {
	case float64:
		return binary.LittleEndian.AppendUint64(head(0x01), math.Float64bits(v))
	case string:
		b = binary.LittleEndian.AppendUint32(head(0x02), uint32(len(v)+1)) //nolint:gosec // a short string
		return append(append(b, v...), 0)
	case map[string]any:
		return append(head(0x03), encode(v)...)
	case []any:
		m := map[string]any{}
		for i, e := range v {
			m[strconv.Itoa(i)] = e
		}
		// An array's keys are 0, 1, …, in order, which sorting them as
		// text would not keep past 9.
		inner := make([]byte, 4)
		for i := range v {
			inner = appendValue(inner, strconv.Itoa(i), m[strconv.Itoa(i)])
		}
		inner = append(inner, 0)
		binary.LittleEndian.PutUint32(inner, uint32(len(inner))) //nolint:gosec // a small array
		return append(head(0x04), inner...)
	case []byte:
		b = binary.LittleEndian.AppendUint32(head(0x05), uint32(len(v))) //nolint:gosec // a short payload
		return append(append(b, 0), v...)
	case ObjectID:
		return append(head(0x07), v[:]...)
	case bool:
		if v {
			return append(head(0x08), 1)
		}
		return append(head(0x08), 0)
	case Date:
		return binary.LittleEndian.AppendUint64(head(0x09), uint64(v)) //nolint:gosec // the bits
	case nil:
		return head(0x0a)
	case int32:
		return binary.LittleEndian.AppendUint32(head(0x10), uint32(v)) //nolint:gosec // the bits
	case Timestamp:
		return binary.LittleEndian.AppendUint64(head(0x11), uint64(v.T)<<32|uint64(v.I))
	case int64:
		return binary.LittleEndian.AppendUint64(head(0x12), uint64(v)) //nolint:gosec // the bits
	case int:
		return binary.LittleEndian.AppendUint64(head(0x12), uint64(v)) //nolint:gosec // the bits
	}
	panic(fmt.Sprintf("mongotest: cannot write %T", v))
}
