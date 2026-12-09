package mongodb

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
)

// The mongodb request type asks a MongoDB server (3.6 on), over its own
// wire protocol, for what mongodb_exporter reads: its role in a replica set
// or a sharded cluster, its serverStatus, the replica set's status as the
// server sees it, each database's size, and, when asked, each collection's.
// Its target is one server, host or host:port (port 27017), or
// tls://host:port; a scrape speaks to that server alone, as a direct
// connection does, so each member of a replica set is a target of its own.
// A scrape:
//   - asks hello (isMaster on a server before 4.4.2), and buildInfo;
//   - with request.username, logs in with SCRAM-SHA-256 or SCRAM-SHA-1 on
//     request.auth_source, admin by default;
//   - asks serverStatus and replSetGetStatus, which a server outside a
//     replica set answers that it is not in one, leaving it null;
//   - asks listDatabases and dbStats of each database request.databases
//     chooses;
//   - with request.collection_stats, lists each chosen database's
//     collections and asks $collStats of each.
//
//	request:
//	  type: mongodb
//	  username: monitor
//	  password_file: /etc/exporter/mongo-password
//
// The answer is one JSON document of the answers, their BSON read into JSON
// (bson.go). A command the server refuses, such as one the user lacks the
// role for, is among errors and leaves its part null; a server that cannot
// be reached, a login that fails, and an answer that is not MongoDB's fail
// the scrape.
//
// It needs nothing outside the standard library: no MongoDB driver, which
// would bring its compression and DNS libraries.

// MongoDBConfig is a mongodb collector's own request keys.
type MongoDBConfig struct {
	// AuthSource is the database the user is of, admin when left out, and
	// AuthMechanism the SCRAM the login speaks.
	AuthSource    string `yaml:"auth_source"`
	AuthMechanism string `yaml:"auth_mechanism"`
	// Databases are patterns a database's whole name matches to be read,
	// every database when left out.
	Databases []string `yaml:"databases"`
	// CollectionStats asks each chosen database's collections' stats.
	CollectionStats bool `yaml:"collection_stats"`
}

// mongoRequest is a mongodb collector's own keys.
func mongoRequest(c *model.Collector) MongoDBConfig {
	own, _ := c.Request.Own.(MongoDBConfig)
	return own
}

const (
	mongoMethod        = "SERVERSTATUS"
	mongoTimeout       = 30 * time.Second
	mechanismSHA256    = "SCRAM-SHA-256"
	mechanismSHA1      = "SCRAM-SHA-1"
	mongoDefaultSource = "admin"
	// mongoMaxPatterns bounds request.databases, mongoMaxDatabases the
	// databases a scrape reads and mongoMaxCollections the collections it
	// reads the stats of, past which it says to narrow the patterns.
	mongoMaxPatterns    = 100
	mongoMaxDatabases   = 1000
	mongoMaxCollections = 1000
)

// mongoPorts gives each scheme of a target its port.
var mongoPorts = map[string]int{"": 27017, "mongodb": 27017, "tls": 27017}

// mongoMechanisms are the values of request.auth_mechanism.
var mongoMechanisms = []string{mechanismSHA256, mechanismSHA1}

// mongoDatabaseName is a database's name as MongoDB takes one: no blank, no
// /\."$ and at most 63 bytes; the schema takes "" too, auth_source left out.
const mongoDatabaseName = `[^/\\. "$\x00]{1,63}`

var mongoDatabaseNameRE = regexp.MustCompile("^" + mongoDatabaseName + "$")

func init() {
	fetch.RegisterRequestType(&fetch.RequestType{
		Name:         fetch.RequestTypeMongoDB,
		Fields:       []string{"username", "password_file", "tls", "max_response_bytes", "allowed_targets", "denied_targets"},
		Config:       MongoDBConfig{},
		KeyRules:     mongoKeyRules,
		Overrides:    []string{"timeout", fetch.PathParamPrefix},
		TargetFields: []string{"timeout"},
		Requester:    mongoRequester{},
		JSONAnswer:   true,
		TargetHint:   func(*model.Collector) (string, string) { return "MongoDB server", "host, host:27017 or tls://host" },
		AnswerHint:   "Paste the JSON document the exporter makes of the server's answers, as the Response of a run shows it",
		UnusedParams: func(c *model.Collector, _ fetch.RequestOverrides, unused string) error {
			return fetch.UnusedParamsIn(c, unused, "its label values")
		},
		Stage: "mongodb",
		CheckFiles: func(c *model.Collector, t *model.StaticTarget) []string {
			if t != nil {
				return nil
			}
			return fetch.BrokerFileWarnings(c, c.Request.TLS != (model.TLSConfig{}))
		},
	})
}

// mongoRequester is the mongodb request type's Requester.
type mongoRequester struct {
	fetch.ParsedTarget[mongoTarget]
}

// mongoTarget reads a mongodb target: label returns the url label of a
// request of it.
type mongoTarget struct{}

func (mongoTarget) Label(target string) (string, error) {
	address, err := fetch.ParseNetTarget("mongodb", target, mongoPorts, false)
	if err != nil {
		return "", err
	}
	return mongoLabel(address), nil
}

// mongoLabel is the url label of a request to address: mongodb:// and the
// server, tls:// for a target written so.
func mongoLabel(address fetch.NetAddress) string {
	if address.Scheme == "tls" {
		return "tls://" + address.HostPort
	}
	return "mongodb://" + address.HostPort
}

// Method is the http_method label of a mongodb request: what a scrape asks
// for above all.
func (mongoRequester) Method(*model.Collector, fetch.RequestOverrides) string { return mongoMethod }

// Validate checks a mongodb collector's request and fills in its defaults.
func (mongoRequester) Validate(c *model.Collector) error {
	r := mongoRequest(c)
	login := c.Request.Username != ""
	switch {
	case (r.AuthSource != "" || r.AuthMechanism != "") && !login:
		return fmt.Errorf("collector %q sets request.auth_source or auth_mechanism without request.username; they are of a login, so name its account", c.Name)
	case r.AuthSource != "" && !mongoDatabaseNameRE.MatchString(r.AuthSource):
		return fmt.Errorf("collector %q request.auth_source %q is no database's name; one is 1 to 63 bytes with no blank and none of /\\.\"$", c.Name, r.AuthSource)
	case r.AuthMechanism != "" && !slices.Contains(mongoMechanisms, r.AuthMechanism):
		return fmt.Errorf("collector %q request.auth_mechanism is %q; want SCRAM-SHA-256 or SCRAM-SHA-1", c.Name, r.AuthMechanism)
	case len(r.Databases) > mongoMaxPatterns:
		return fmt.Errorf("collector %q request.databases has %d patterns, more than %d", c.Name, len(r.Databases), mongoMaxPatterns)
	}
	for i, pattern := range r.Databases {
		if _, err := regexp.Compile("^(?:" + pattern + ")$"); err != nil || pattern == "" || len(pattern) > 1000 {
			return fmt.Errorf("collector %q request.databases[%d] %q is no regular expression of 1 to 1000 bytes (RE2)", c.Name, i, pattern)
		}
	}
	if login {
		if r.AuthSource == "" {
			r.AuthSource = mongoDefaultSource
		}
		if r.AuthMechanism == "" {
			r.AuthMechanism = mechanismSHA256
		}
	}
	c.Request.Own = r
	return fetch.CheckBrokerAccount(c)
}

// mongoKeyRules is what the configuration schema says of a mongodb
// collector's own keys.
func mongoKeyRules() map[string]map[string]any {
	return map[string]map[string]any{
		"auth_source":      {"pattern": "^(?:" + mongoDatabaseName + ")?$", "description": "mongodb, with username: the database the user is of, which the login is made on; admin when left out."},
		"auth_mechanism":   {"enum": fetch.SchemaOptionalEnum(mongoMechanisms), "description": "mongodb, with username: SCRAM-SHA-256, the default, or SCRAM-SHA-1, for a user made without SHA-256 credentials or a server before 4.0."},
		"databases":        {"maxItems": mongoMaxPatterns, "items": map[string]any{"type": "string", "minLength": 1, "maxLength": 1000}, "description": "mongodb: regular expressions (RE2) a database's whole name matches to be read, dbStats and, with collection_stats, its collections; every database when left out."},
		"collection_stats": {"description": "mongodb: also list each chosen database's collections and read their stats ($collStats): count, size, storage and indexes. false when left out. See docs/MONGODB.md#collections."},
	}
}

// Fetch performs one request of a mongodb collector.
func (mongoRequester) Fetch(ctx context.Context, target string, c *model.Collector, overrides fetch.RequestOverrides, _ http.Header) (*fetch.HTTPResponse, error) {
	start := time.Now()
	address, err := fetch.ParseNetTarget("mongodb", target, mongoPorts, false)
	if err != nil {
		return nil, err
	}
	ctx, cancel := fetch.NetBudget(ctx, overrides, mongoTimeout)
	defer cancel()
	if ctx, err = fetch.NetGuard(ctx, c, "mongodb", address.HostPort); err != nil {
		return nil, err
	}
	password, err := fetch.NetPassword(c)
	if err != nil {
		return nil, err
	}
	var cfg *tls.Config
	if address.Scheme == "tls" {
		if cfg, err = fetch.BrokerTLSConfig(c); err != nil {
			return nil, err
		}
	}
	at := fetch.TraceRequestAt(ctx, mongoMethod, mongoLabel(address), nil, "", false)
	doc, err := mongoScrape(ctx, c, address, cfg, password)
	if err != nil {
		at.Outcome("error: "+err.Error(), true)
		return nil, err
	}
	at.Outcome(fmt.Sprintf("%d databases, %d errors", len(doc.Databases), len(doc.Errors)), false)
	_, port, _ := net.SplitHostPort(address.HostPort)
	doc.Host = address.Host
	doc.Port, _ = strconv.Atoi(port)
	doc.DurationSeconds = time.Since(start).Seconds()
	return fetch.AnswerJSON(doc, target, c, start)
}

// tooLarge is the failure of answers past the response limit.
func tooLarge(limit int64) error {
	return model.MarkError(model.Errorf("the server's answers come to more than the response limit of %d bytes; raise request.max_response_bytes or limits.max_response_bytes, or narrow request.databases", model.Size(limit)), model.ErrLimitExceeded)
}

// unauthorized is a command error as the document's errors hold it, with
// what to do of a command refused for want of a login or a role: user is
// the collector's username, "" without a login.
func unauthorized(err error, user string) string {
	switch {
	case codeOf(err) != codeUnauthorized:
		return err.Error()
	case user == "":
		return err.Error() + "; the server asks for a login, which request.username and password_file make"
	}
	return err.Error() + "; the user lacks a role the command needs, which docs/MONGODB.md#the-user lists"
}

// mongoDocument is what a scrape found, as the transforms read it.
type mongoDocument struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	// Address is the address the connection was made to, and TLS whether
	// it speaks TLS.
	Address string `json:"address"`
	TLS     bool   `json:"tls"`
	// Hello is hello's answer: the server's role, its replica set and its
	// hosts. Version is buildInfo's version.
	Hello   map[string]any `json:"hello"`
	Version string         `json:"version"`
	// ServerStatus and ReplSetStatus are the commands' answers, as the
	// server gave them; ReplSetStatus is null outside a replica set.
	ServerStatus    map[string]any       `json:"server_status"`
	ReplSetStatus   map[string]any       `json:"repl_set_status"`
	Databases       []mongoDatabaseDoc   `json:"databases"`
	Collections     []mongoCollectionDoc `json:"collections"`
	Errors          []string             `json:"errors"`
	DurationSeconds float64              `json:"duration_seconds"`
}

// mongoDatabaseDoc is a database: listDatabases's line of it and its
// dbStats.
type mongoDatabaseDoc struct {
	Name       string         `json:"name"`
	SizeOnDisk float64        `json:"size_on_disk"`
	Empty      bool           `json:"empty"`
	Stats      map[string]any `json:"stats"`
}

// mongoCollectionDoc is a collection's storage stats, summed over the
// shards that hold it.
type mongoCollectionDoc struct {
	Database       string             `json:"database"`
	Name           string             `json:"name"`
	Count          float64            `json:"count"`
	Size           float64            `json:"size"`
	StorageSize    float64            `json:"storage_size"`
	Indexes        float64            `json:"indexes"`
	TotalIndexSize float64            `json:"total_index_size"`
	IndexSizes     map[string]float64 `json:"index_sizes"`
}

// mongoScrape connects, logs in and asks the server what the collector
// reads.
func mongoScrape(ctx context.Context, c *model.Collector, address fetch.NetAddress, cfg *tls.Config, password string) (*mongoDocument, error) {
	plain, err := fetch.NetDial(ctx, address, cfg)
	if err != nil {
		return nil, err
	}
	defer plain.End()
	limit := fetch.ResponseLimit(c)
	conn := &mongoConn{NetConn: plain, ctx: ctx, server: address.HostPort, user: c.Request.Username, tls: cfg != nil, limit: limit, left: limit}
	doc := &mongoDocument{Address: plain.RemoteAddr().String(), TLS: cfg != nil, Errors: []string{}}
	// hello needs no login, and says whether the server is one.
	if doc.Hello, err = conn.command("admin", bsonDoc{{"hello", 1}}); codeOf(err) == codeCommandNotFound {
		doc.Hello, err = conn.command("admin", bsonDoc{{"isMaster", 1}})
	}
	if err != nil {
		return nil, err
	}
	r := mongoRequest(c)
	if c.Request.Username != "" {
		if err := conn.login(r.AuthSource, r.AuthMechanism, c.Request.Username, password); err != nil {
			return nil, err
		}
	}
	// A command the server refuses is the document's error; one that does
	// not come back fails the scrape.
	note := func(err error) error {
		if codeOf(err) == 0 {
			return err
		}
		doc.Errors = append(doc.Errors, unauthorized(err, conn.user))
		return nil
	}
	if info, err := conn.command("admin", bsonDoc{{"buildInfo", 1}}); err != nil {
		if err := note(err); err != nil {
			return nil, err
		}
	} else {
		doc.Version, _ = info["version"].(string)
	}
	if doc.ServerStatus, err = conn.command("admin", bsonDoc{{"serverStatus", 1}}); err != nil {
		if err := note(err); err != nil {
			return nil, err
		}
	}
	if doc.ReplSetStatus, err = conn.command("admin", bsonDoc{{"replSetGetStatus", 1}}); err != nil {
		// A server outside a replica set, and mongos, have no status.
		if code := codeOf(err); code != codeNoReplicationEnabled && code != codeCommandNotFound {
			if err := note(err); err != nil {
				return nil, err
			}
		}
	}
	if err := conn.databases(doc, r); err != nil {
		if err := note(err); err != nil {
			return nil, err
		}
	}
	return doc, nil
}

// databases lists the databases, keeps those request.databases chooses, and
// asks dbStats of each and, with collection_stats, their collections'
// stats. A database whose dbStats is refused is listed without stats.
func (c *mongoConn) databases(doc *mongoDocument, r MongoDBConfig) error {
	answer, err := c.command("admin", bsonDoc{{"listDatabases", 1}, {"nameOnly", false}})
	if err != nil {
		return err
	}
	var chosen *regexp.Regexp
	if len(r.Databases) > 0 {
		chosen = regexp.MustCompile("^(?:" + strings.Join(r.Databases, "|") + ")$")
	}
	list, _ := answer["databases"].([]any)
	doc.Databases = []mongoDatabaseDoc{}
	for _, item := range list {
		entry, _ := item.(map[string]any)
		name, _ := entry["name"].(string)
		if name == "" || chosen != nil && !chosen.MatchString(name) {
			continue
		}
		if len(doc.Databases) == mongoMaxDatabases {
			return fmt.Errorf("%s lists more than %d databases; narrow request.databases", c.server, mongoMaxDatabases)
		}
		database := mongoDatabaseDoc{Name: name}
		database.SizeOnDisk, _ = number(entry["sizeOnDisk"])
		database.Empty, _ = entry["empty"].(bool)
		if database.Stats, err = c.command(name, bsonDoc{{"dbStats", 1}, {"scale", 1}}); err != nil {
			if codeOf(err) == 0 {
				return err
			}
			doc.Errors = append(doc.Errors, unauthorized(err, c.user))
		}
		delete(database.Stats, "db")
		doc.Databases = append(doc.Databases, database)
	}
	if !r.CollectionStats {
		return nil
	}
	doc.Collections = []mongoCollectionDoc{}
	for _, database := range doc.Databases {
		if err := c.collections(doc, database.Name); err != nil {
			if codeOf(err) == 0 {
				return err
			}
			doc.Errors = append(doc.Errors, unauthorized(err, c.user))
		}
	}
	return nil
}

// collections lists database's collections, views left out, and asks
// $collStats of each.
func (c *mongoConn) collections(doc *mongoDocument, database string) error {
	names, err := c.cursor(database, bsonDoc{{"listCollections", 1}, {"nameOnly", true}, {"filter", bsonDoc{{"type", "collection"}}}}, "$cmd.listCollections")
	if err != nil {
		return err
	}
	for _, item := range names {
		// A system collection, such as admin's system.users or a
		// database's system.profile, is the server's own: clusterMonitor
		// may not read its stats, and mongodb_exporter reads none.
		name, _ := item["name"].(string)
		if name == "" || strings.HasPrefix(name, "system.") {
			continue
		}
		if len(doc.Collections) == mongoMaxCollections {
			return fmt.Errorf("%s has more than %d collections in the chosen databases; narrow request.databases", c.server, mongoMaxCollections)
		}
		stats, err := c.cursor(database, bsonDoc{{"aggregate", name}, {"pipeline", []bsonDoc{{{"$collStats", bsonDoc{{"storageStats", bsonDoc{}}}}}}}, {"cursor", bsonDoc{}}}, name)
		if err != nil {
			if codeOf(err) == 0 {
				return err
			}
			doc.Errors = append(doc.Errors, unauthorized(err, c.user))
			continue
		}
		collection := mongoCollectionDoc{Database: database, Name: name, IndexSizes: map[string]float64{}}
		for _, shard := range stats {
			storage, _ := shard["storageStats"].(map[string]any)
			add := func(to *float64, key string) {
				if v, ok := number(storage[key]); ok {
					*to += v
				}
			}
			add(&collection.Count, "count")
			add(&collection.Size, "size")
			add(&collection.StorageSize, "storageSize")
			add(&collection.Indexes, "nindexes")
			add(&collection.TotalIndexSize, "totalIndexSize")
			sizes, _ := storage["indexSizes"].(map[string]any)
			for index, size := range sizes {
				if v, ok := number(size); ok {
					collection.IndexSizes[index] += v
				}
			}
		}
		doc.Collections = append(doc.Collections, collection)
	}
	return nil
}

// cursor runs a command that answers with a cursor and returns every
// document of it, asking getMore of collection, on database, while the
// cursor has more, up to mongoMaxCollections documents. A cursor left with
// more is killed, which the server would otherwise keep open until its
// cursor timeout, ten minutes, at every scrape.
func (c *mongoConn) cursor(database string, cmd bsonDoc, collection string) ([]map[string]any, error) {
	answer, err := c.command(database, cmd)
	var docs []map[string]any
	for err == nil {
		cursor, _ := answer["cursor"].(map[string]any)
		batch, _ := cursor["firstBatch"].([]any)
		if next, ok := cursor["nextBatch"].([]any); ok {
			batch = next
		}
		for _, item := range batch {
			if d, ok := item.(map[string]any); ok {
				docs = append(docs, d)
			}
		}
		id, _ := cursor["id"].(int64)
		switch {
		case id == 0:
			return docs, nil
		case len(docs) > mongoMaxCollections:
			// What the server answers changes nothing: a connection that
			// failed fails the next command.
			_, _ = c.command(database, bsonDoc{{"killCursors", collection}, {"cursors", []int64{id}}})
			return docs, nil
		}
		answer, err = c.command(database, bsonDoc{{"getMore", id}, {"collection", collection}})
	}
	return nil, err
}
