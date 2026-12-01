package sql

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"github.com/eenchev/prometheus-universal-exporter/internal/fetch"
	"github.com/eenchev/prometheus-universal-exporter/internal/model"
	"github.com/microsoft/go-mssqldb/msdsn"
)

// The sqlserver login-only encryption, encrypt false or left out, does not
// verify the server's certificate when no tls key is set, as SQL Server's
// own tools do not: its default certificate is one it made itself. With a
// tls key, or with encrypt true, the certificate is verified as the keys
// say.
func TestSQLServerLoginOnlyEncryptionVerifiesTheCertificateOnlyAsTLSKeysSay(t *testing.T) {
	d := sqlDriverTable[fetch.SQLDriverSQLServer]
	for _, tc := range []struct {
		options  map[string]string
		tls      model.TLSConfig
		insecure bool
	}{
		{nil, model.TLSConfig{}, true},
		{map[string]string{"encrypt": "false"}, model.TLSConfig{}, true},
		{map[string]string{"encrypt": "false"}, model.TLSConfig{ServerName: "db.internal"}, false},
		{map[string]string{"encrypt": "false"}, model.TLSConfig{InsecureSkipVerify: true}, true},
		{map[string]string{"encrypt": "true"}, model.TLSConfig{}, false},
		{map[string]string{"encrypt": "strict"}, model.TLSConfig{}, false},
		{nil, model.TLSConfig{ServerName: "db.internal"}, false},
	} {
		config, _, err := sqlTLSConfig(d, &sqlBase{tls: tc.tls}, tc.options, "db.example")
		if err != nil {
			t.Fatal(err)
		}
		spec := sqlSpec(t, "1433", config, tc.options)
		msconfig, err := sqlServerConfig(spec)
		if err != nil {
			t.Fatal(err)
		}
		if msconfig.TLSConfig == nil || msconfig.TLSConfig.InsecureSkipVerify != tc.insecure {
			t.Errorf("%v %+v: %+v, want the certificate verified %t", tc.options, tc.tls, msconfig.TLSConfig, !tc.insecure)
		}
	}
}

// A sqlserver connection whose login is to be encrypted is refused, with a
// sentence saying what to change, when the server answers that it does not
// support encryption: the server never receives the login. With encrypt
// disable the login is sent unencrypted, as asked; and a server that
// answers it encrypts gets the TLS handshake, the answer reaching the driver
// unchanged.
func TestSQLServerNeverSendsTheLoginUnencryptedUnlessToldTo(t *testing.T) {
	for _, tc := range []struct {
		options map[string]string
		answer  byte
		refused bool
		next    byte
	}{
		{nil, sqlServerEncryptNotSupported, true, 0},
		{map[string]string{"encrypt": "false"}, sqlServerEncryptNotSupported, true, 0},
		{map[string]string{"encrypt": "disable"}, sqlServerEncryptNotSupported, false, 0x10},
		{nil, 0, false, 0x12},
	} {
		port, next := tdsPreloginResponder(t, tc.answer)
		config, _, err := sqlTLSConfig(sqlDriverTable[fetch.SQLDriverSQLServer], &sqlBase{}, tc.options, "127.0.0.1")
		if err != nil {
			t.Fatal(err)
		}
		spec := sqlSpec(t, port, config, tc.options)
		spec.dial = sqlDial(nil, "127.0.0.1", 0)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_, err = connectSQLServer(ctx, spec)
		cancel()
		if errors.Is(err, errSQLServerNoEncryption) != tc.refused {
			t.Errorf("%v: %v, want refused %t", tc.options, err, tc.refused)
		}
		if got := <-next; got != tc.next {
			t.Errorf("%v: the server next received a packet of type %#x, want %#x (none is 0)", tc.options, got, tc.next)
		}
	}
}

// tdsPreloginResponder is a stand-in for SQL Server that reads a client's
// prelogin, answers it with the encryption value answer, and sends the type
// of the next packet the client writes, 0 when it writes none, before it
// closes the connection.
func tdsPreloginResponder(t *testing.T, answer byte) (port string, next chan byte) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	next = make(chan byte, 4)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			if _, err := tdsReadPacket(conn); err == nil {
				_, _ = conn.Write(tdsPreloginAnswer(answer))
			}
			header, _ := tdsReadPacket(conn)
			next <- header
			_ = conn.Close()
		}
	}()
	_, port, _ = net.SplitHostPort(listener.Addr().String())
	return port, next
}

// tdsReadPacket reads one TDS packet from r and gives its type.
func tdsReadPacket(r io.Reader) (byte, error) {
	header := make([]byte, 8)
	if _, err := io.ReadFull(r, header); err != nil {
		return 0, err
	}
	_, err := io.CopyN(io.Discard, r, int64(binary.BigEndian.Uint16(header[2:4]))-8)
	return header[0], err
}

// tdsPreloginAnswer is a prelogin answer packet with a VERSION and the
// ENCRYPTION option encrypt.
func tdsPreloginAnswer(encrypt byte) []byte {
	payload := []byte{0x00, 0, 11, 0, 6, 0x01, 0, 17, 0, 1, 0xff, 16, 0, 0x07, 0xd0, 0, 0, encrypt}
	return tdsPacket(4, 1, payload)
}

// tdsPacket is a TDS packet of type with status and payload.
func tdsPacket(typ, status byte, payload []byte) []byte {
	packet := []byte{typ, status, 0, 0, 0, 0, 1, 0}
	binary.BigEndian.PutUint16(packet[2:4], uint16(8+len(payload)))
	return append(packet, payload...)
}

// The prelogin guard hands the driver every answer it does not refuse
// byte for byte, whether in one packet or several, malformed or not, and
// reads the ENCRYPTION option as the driver does: the last one given,
// TRACEID's data left unchecked.
func TestTheSQLServerPreloginGuardHandsOnWhatItDoesNotRefuse(t *testing.T) {
	notSup := []byte{0x01, 0, 6, 0, 1, 0xff, sqlServerEncryptNotSupported}
	for _, tc := range []struct {
		name    string
		answer  []byte
		refused bool
	}{
		{"not supported", tdsPreloginAnswer(sqlServerEncryptNotSupported), true},
		{"off", tdsPreloginAnswer(0), false},
		{"required", tdsPreloginAnswer(3), false},
		{"not supported in two packets", append(tdsPacket(4, 0, notSup[:3]), tdsPacket(4, 1, notSup[3:])...), true},
		{"twice, the last on", tdsPacket(4, 1, []byte{0x01, 0, 11, 0, 1, 0x01, 0, 12, 0, 1, 0xff, 2, 0}), false},
		{"twice, the last not supported", tdsPacket(4, 1, []byte{0x01, 0, 11, 0, 1, 0x01, 0, 12, 0, 1, 0xff, 0, 2}), true},
		{"after a trace id", tdsPacket(4, 1, []byte{0x05, 0xff, 0xff, 0, 9, 0x01, 0, 11, 0, 1, 0xff, 2}), true},
		{"out of bounds", tdsPacket(4, 1, []byte{0x01, 0, 40, 0, 1, 0xff, 2}), false},
		{"no terminator", tdsPacket(4, 1, []byte{0x01, 0, 5, 0, 1, 2}), false},
		{"empty", tdsPacket(4, 1, nil), false},
		{"short header", []byte{4, 1, 0, 4, 0, 0, 1, 0, 9, 9}, false},
		{"cut short", tdsPreloginAnswer(sqlServerEncryptNotSupported)[:12], false},
	} {
		client, server := net.Pipe()
		go func() {
			_, _ = server.Write(append(tc.answer, "after"...))
			_ = server.Close()
		}()
		got, err := io.ReadAll(&sqlServerPreloginGuard{Conn: client})
		_ = client.Close()
		if errors.Is(err, errSQLServerNoEncryption) != tc.refused || tc.refused && len(got) != 0 ||
			!tc.refused && !bytes.Equal(got, append(tc.answer, "after"...)) {
			t.Errorf("%s: %q %v", tc.name, got, err)
		}
	}
}

// A connection's TLS follows its driver's TLS option: none where the option
// turns it off, or where no option and no tls key ask for it; otherwise
// TLS to the tls keys' server_name or the host, verifying the certificate
// unless the option or insecure_skip_verify says not to. sqlserver's
// encrypt false, which encrypts the login alone, verifies the certificate
// only when a tls key says how. The digest a connection is shared by
// tells the configurations apart.
func TestASQLConnectionsTLSFollowsItsDriversOption(t *testing.T) {
	type want struct {
		tls               bool
		server            string
		skipsVerification bool
	}
	keys := model.TLSConfig{ServerName: "db.internal"}
	digests := map[string]string{}
	for _, tc := range []struct {
		driver string
		option string
		keys   model.TLSConfig
		want   want
	}{
		{fetch.SQLDriverPostgres, "", model.TLSConfig{}, want{}},
		{fetch.SQLDriverPostgres, "disable", keys, want{}},
		{fetch.SQLDriverPostgres, "", keys, want{true, "db.internal", false}},
		{fetch.SQLDriverPostgres, "require", model.TLSConfig{}, want{true, "db.example", true}},
		{fetch.SQLDriverPostgres, "verify-full", model.TLSConfig{}, want{true, "db.example", false}},
		{fetch.SQLDriverPostgres, "verify-full", model.TLSConfig{InsecureSkipVerify: true}, want{true, "db.example", true}},
		{fetch.SQLDriverMySQL, "skip-verify", keys, want{true, "db.internal", true}},
		{fetch.SQLDriverMySQL, "true", model.TLSConfig{}, want{true, "db.example", false}},
		{fetch.SQLDriverSQLServer, "disable", model.TLSConfig{}, want{}},
		{fetch.SQLDriverSQLServer, "false", model.TLSConfig{}, want{true, "db.example", true}},
		{fetch.SQLDriverSQLServer, "false", keys, want{true, "db.internal", false}},
		{fetch.SQLDriverSQLServer, "strict", model.TLSConfig{}, want{true, "db.example", false}},
	} {
		d := sqlDriverTable[tc.driver]
		var options map[string]string
		if tc.option != "" {
			options = map[string]string{d.tlsOption: tc.option}
		}
		got, digest, err := sqlTLSConfig(d, &sqlBase{tls: tc.keys}, options, "db.example")
		if err != nil {
			t.Fatalf("%s %q: %v", tc.driver, tc.option, err)
		}
		if (got != nil) != tc.want.tls || got != nil && (got.ServerName != tc.want.server || got.InsecureSkipVerify != tc.want.skipsVerification) {
			t.Errorf("%s %q %+v: %+v, want %+v", tc.driver, tc.option, tc.keys, got, tc.want)
		}
		if got == nil {
			continue
		}
		shown := fmt.Sprintf("%s %t", got.ServerName, got.InsecureSkipVerify)
		if was, seen := digests[digest]; seen && was != shown {
			t.Errorf("%s and %s share the digest %s", was, shown, digest)
		}
		digests[digest] = shown
	}
	if len(digests) < 4 {
		t.Errorf("the configurations made %d digests", len(digests))
	}
}

// A sqlserver connection's configuration is the collector's address,
// account, database and application name, encrypted as encrypt says, true
// when tls keys are given and false otherwise. Its TLS is the tls keys'
// where it encrypts, and a connection that encrypts the login alone with no
// tls key trusts the server's certificate.
func TestTheSQLServerConfigurationIsTheCollectors(t *testing.T) {
	keys := &tls.Config{ServerName: "db.example", MinVersion: tls.VersionTLS12}
	for _, tc := range []struct {
		tls        *tls.Config
		encrypt    string
		database   string
		encryption msdsn.Encryption
		trusts     bool
	}{
		{nil, "", "", msdsn.EncryptionOff, true},
		{nil, "false", "app", msdsn.EncryptionOff, true},
		{keys, "", "app", msdsn.EncryptionRequired, false},
		{keys, "false", "", msdsn.EncryptionOff, false},
		{keys, "disable", "", msdsn.EncryptionDisabled, false},
		{nil, "true", "", msdsn.EncryptionRequired, false},
		{keys, "strict", "app", msdsn.EncryptionStrict, false},
	} {
		var options map[string]string
		if tc.encrypt != "" {
			options = map[string]string{"encrypt": tc.encrypt}
		}
		spec := sqlSpec(t, "1433", tc.tls, options)
		spec.database = tc.database
		got, err := sqlServerConfig(spec)
		where := fmt.Sprintf("tls %t, encrypt %q", tc.tls != nil, tc.encrypt)
		if err != nil {
			t.Errorf("%s: %v", where, err)
			continue
		}
		if got.Host != spec.host || got.Port != 1433 || got.User != spec.username || got.Password != spec.password || got.Database != tc.database || got.AppName != spec.appName {
			t.Errorf("%s: connects to %s:%d as %s/%s to %q as %q", where, got.Host, got.Port, got.User, got.Password, got.Database, got.AppName)
		}
		if got.Encryption != tc.encryption || got.TrustServerCertificate != tc.trusts {
			t.Errorf("%s: encryption %d, trusts the certificate %t; want %d, %t", where, got.Encryption, got.TrustServerCertificate, tc.encryption, tc.trusts)
		}
		if tc.tls != nil && tc.encryption != msdsn.EncryptionDisabled && got.TLSConfig != tc.tls {
			t.Errorf("%s: TLS %+v, want the tls keys'", where, got.TLSConfig)
		}
		if tc.trusts && (got.TLSConfig == nil || !got.TLSConfig.InsecureSkipVerify) {
			t.Errorf("%s: TLS %+v, want the certificate trusted", where, got.TLSConfig)
		}
	}
}

// A SQL Server connection sets TEXTSIZE to twice the response limit and two
// bytes, so that the server cuts a varchar(max), nvarchar(max) or
// varbinary(max) value longer than that rather than the driver reading it
// whole, and a cut value is still over the limit as the exporter reads it;
// with no limit the driver's own unlimited TEXTSIZE stays, and the largest
// limit asks for the most TEXTSIZE takes.
func TestASQLServerConnectionHasTheServerCutValuesFarOverTheResponseLimit(t *testing.T) {
	spec := sqlSpec(t, "1433", nil, nil)
	spec.limit = 1 << 20
	connector, err := sqlServerConnector(spec)
	if err != nil {
		t.Fatal(err)
	}
	if connector.SessionInitSQL != "SET TEXTSIZE 2097154" {
		t.Errorf("the connection runs %q", connector.SessionInitSQL)
	}
	spec.limit = 0
	if connector, err = sqlServerConnector(spec); err != nil || connector.SessionInitSQL != "" {
		t.Errorf("with no limit the connection runs %q (%v)", connector.SessionInitSQL, err)
	}
	if got := sqlServerTextSize(fetch.MaxResponseLimit); got != "SET TEXTSIZE 2147483646" {
		t.Errorf("the largest limit: %q", got)
	}
}
