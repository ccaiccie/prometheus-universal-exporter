package fetch

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"hash"
	"strconv"
	"strings"

	"github.com/eenchev/prometheus-universal-exporter/internal/hook"
)

// A SCRAM login (RFC 5802, RFC 7677), as the kafka and mongodb request
// types log in: the client's first message with a nonce, the server's with
// its nonce, the salt and the iterations, the client's proof, and the
// server's signature, which shows that it knows the password and is
// checked. Each type carries the messages in its own protocol, through
// authenticate.

// SCRAMMaxIterations bounds the iterations a server may ask a SCRAM login
// to hash the password with: Kafka refuses more than 16,384, MongoDB's
// default is 15,000 for SHA-256, and a server that asked for millions
// would hold the scrape for seconds.
const SCRAMMaxIterations = 100_000

// SCRAMLogin is one SCRAM login: Peer is who is logged in to and Mechanism
// what the login is called, as its failures name them; Hash is the
// mechanism's hash, and Protocol the error a server's answer that does not
// read wraps.
type SCRAMLogin struct {
	Peer, Mechanism    string
	Username, Password string
	Hash               func() hash.Hash
	Protocol           error
}

// SCRAMNonce is a SCRAM login's nonce: 24 random bytes in base64. A test
// sets its own, to check a login against RFC 7677's example.
var SCRAMNonce = hook.New(func() string {
	nonce := make([]byte, 24)
	_, _ = rand.Read(nonce)
	return base64.RawStdEncoding.EncodeToString(nonce)
})

// Run runs the login, each message sent by authenticate, which returns the
// server's answer to it.
func (l SCRAMLogin) Run(authenticate func([]byte) ([]byte, error)) error {
	size := l.Hash().Size()
	clientNonce := SCRAMNonce.Get()()
	firstBare := "n=" + scramName(l.Username) + ",r=" + clientNonce
	serverFirst, err := authenticate([]byte("n,," + firstBare))
	if err != nil {
		return err
	}
	fields := scramFields(string(serverFirst))
	serverNonce, salt64, rounds := fields["r"], fields["s"], fields["i"]
	salt, saltErr := base64.StdEncoding.DecodeString(salt64)
	iterations, roundsErr := strconv.Atoi(rounds)
	switch {
	case fields["e"] != "":
		return fmt.Errorf("%s refused the %s login of %q: %s", l.Peer, l.Mechanism, l.Username, BrokerSaid(fields["e"]))
	case !strings.HasPrefix(serverNonce, clientNonce) || len(serverNonce) == len(clientNonce):
		return fmt.Errorf("%s answered the %s login with a nonce that does not extend the client's, which SCRAM requires", l.Peer, l.Mechanism)
	case saltErr != nil || len(salt) == 0 || roundsErr != nil || iterations < 1:
		return fmt.Errorf("%s answered the %s login without a salt and a count of iterations that read, which is %w", l.Peer, l.Mechanism, l.Protocol)
	case iterations > SCRAMMaxIterations:
		return fmt.Errorf("%s asked the %s login to hash the password %d times, more than the %d a scrape does", l.Peer, l.Mechanism, iterations, SCRAMMaxIterations)
	}
	salted, err := pbkdf2.Key(l.Hash, l.Password, salt, iterations, size)
	if err != nil {
		return fmt.Errorf("the %s login: %w", l.Mechanism, err)
	}
	mac := func(key []byte, text string) []byte {
		h := hmac.New(l.Hash, key)
		h.Write([]byte(text))
		return h.Sum(nil)
	}
	clientKey := mac(salted, "Client Key")
	stored := l.Hash()
	stored.Write(clientKey)
	withoutProof := "c=biws,r=" + serverNonce
	authMessage := firstBare + "," + string(serverFirst) + "," + withoutProof
	proof := mac(stored.Sum(nil), authMessage)
	for i := range proof {
		proof[i] ^= clientKey[i]
	}
	serverFinal, err := authenticate([]byte(withoutProof + ",p=" + base64.StdEncoding.EncodeToString(proof)))
	if err != nil {
		return err
	}
	final := scramFields(string(serverFinal))
	if final["e"] != "" {
		return fmt.Errorf("%s refused the %s login of %q: %s", l.Peer, l.Mechanism, l.Username, BrokerSaid(final["e"]))
	}
	signature, err := base64.StdEncoding.DecodeString(final["v"])
	if err != nil || subtle.ConstantTimeCompare(signature, mac(mac(salted, "Server Key"), authMessage)) != 1 {
		return fmt.Errorf("%s answered the %s login with a signature that does not match the password: it does not know the account's password, and may not be the server it says", l.Peer, l.Mechanism)
	}
	return nil
}

// scramName is a user's name as SCRAM writes it: = and , escaped.
func scramName(name string) string {
	return strings.NewReplacer("=", "=3D", ",", "=2C").Replace(name)
}

// scramFields reads a SCRAM message's attributes, k=value separated by
// commas.
func scramFields(message string) map[string]string {
	fields := map[string]string{}
	for part := range strings.SplitSeq(message, ",") {
		if key, value, found := strings.Cut(part, "="); found && len(key) == 1 {
			if _, seen := fields[key]; !seen {
				fields[key] = value
			}
		}
	}
	return fields
}
