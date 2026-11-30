package model

import (
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// A mapping key may be an alias of an anchored scalar: with x: [&p body],
// request: {*p : text} sets the body, which is how yaml.v3 decodes it. In the
// node tree such a key is an alias node whose Value is the anchor's name, p,
// and the code that reads a mapping's keys from the tree itself — the unknown
// keys of otlp, web.basic_auth and a static target's request, the switch of
// the first two, the request's PathSet and BodySet, the keys of a cache —
// matched that name: a valid alias key was refused as an unknown field, and
// an anchor named path that holds body set PathSet. Each now reads a key as
// the decoder does (KeyName), and is held here to yaml.v3's own decoding of
// the same document into the same structs without their UnmarshalYAML.

type (
	plainOTLP    OTLPConfig
	plainAuth    ExporterBasicAuth
	plainRequest TargetRequestConfig
	plainCache   CacheConfig
)

// aliasKeyBlocks holds every block that reads its own keys, and anchors for
// the documents below to use as keys and to merge.
type aliasKeyBlocks struct {
	X       []string             `yaml:"x"`
	Base    map[string]any       `yaml:"base"`
	OTLP    *OTLPConfig          `yaml:"otlp"`
	Auth    *ExporterBasicAuth   `yaml:"auth"`
	Request *TargetRequestConfig `yaml:"request"`
	Cache   *CacheConfig         `yaml:"cache"`
}

// aliasKeyOracle is aliasKeyBlocks as yaml.v3 decodes it on its own: the
// same blocks without the code that checks their keys.
type aliasKeyOracle struct {
	X       []string       `yaml:"x"`
	Base    map[string]any `yaml:"base"`
	OTLP    *plainOTLP     `yaml:"otlp"`
	Auth    *plainAuth     `yaml:"auth"`
	Request *plainRequest  `yaml:"request"`
	Cache   *plainCache    `yaml:"cache"`
}

// decodeKnown decodes a document as the configuration's loader does, refusing
// unknown keys.
func decodeKnown(document string, out any) error {
	decoder := yaml.NewDecoder(strings.NewReader(document))
	decoder.KnownFields(true)
	return decoder.Decode(out)
}

// A key that is an alias is the key its anchor holds in every block that
// checks its own keys, alone, in a mapping merged in and in a list of them:
// accepted where that key is, with the value yaml.v3 decodes, and refused
// where it is unknown, in the message naming the key it stands for. An alias
// of <<, which yaml.v3 reads as the text "<<" and not as a merge, is an
// unknown key as yaml.v3 says. A request's path and body are set as the keys
// the document means, whatever their anchors are called.
func TestAKeyThatIsAnAliasIsTheKeyItsAnchorHolds(t *testing.T) {
	const names = "x: [&on enabled, &ep endpoint, &u username, &pw password, &path body, &body path, &t ttl, &s stale_if_error, &a attempts, &m <<, &bad endpiont, &user user, &pth pth, &ttll ttll]\n"
	for _, test := range []struct {
		name, document, want string
		// unswitched is a block that sets keys without enabled, which
		// yaml.v3 alone has no rule against.
		unswitched bool
		pathSet    bool
		bodySet    bool
	}{
		{name: "otlp", document: "otlp: {*on : true, *ep : 'http://c.invalid:4318'}\n"},
		{name: "otlp merging alias keys", document: "base: {o: &o {*ep : 'http://c.invalid:4318'}}\notlp: {<<: *o, *on : true}\n"},
		{name: "otlp merging a list", document: "base: {o: &o {*ep : 'http://c.invalid:4318'}, p: &p {*on : true, *ep : other}}\notlp: {<<: [*o, *p]}\n"},
		{name: "otlp's unknown key", document: "otlp: {*on : true, *bad : x}\n", want: "line 2: field endpiont not found in type model.OTLPConfig"},
		{name: "otlp's alias of <<", document: "base: {o: &o {endpoint: e}}\notlp: {*on : true, *m : *o}\n", want: "line 3: field << not found in type model.OTLPConfig"},
		{name: "otlp without enabled", document: "otlp: {*ep : e, *u : x}\n", unswitched: true, want: "line 2: otlp sets endpoint and username but not enabled"},
		{name: "basic_auth", document: "auth: {*on : true, *u : admin, *pw : secret}\n"},
		{name: "basic_auth's unknown key", document: "auth: {*on : true, *user : admin}\n", want: "line 2: field user not found in type model.ExporterBasicAuth"},
		{name: "request's path and body swapped", document: "request: {*path : from the target, *body : /target}\n", pathSet: true, bodySet: true},
		{name: "request's body under an anchor named path", document: "request: {*path : ''}\n", bodySet: true},
		{name: "request's path under an anchor named body", document: "request: {method: POST, *body : /p}\n", pathSet: true},
		{name: "request merging an alias key", document: "base: {r: &r {*path : merged body}}\nrequest: {<<: *r}\n", bodySet: true},
		{name: "request's nested alias key", document: "request: {retry: {*a : 2}}\n"},
		{name: "request's unknown key", document: "request: {*pth : /x}\n", want: "line 2: field pth not found in type model.TargetRequestConfig"},
		{name: "cache", document: "cache: {*t : 1m, *s : 1h}\n"},
		{name: "cache merging alias keys", document: "base: {c: &c {*t : 1m}, d: &d {*s : 1h, *t : 5m}}\ncache: {<<: [*c, *d]}\n"},
		{name: "cache's unknown key", document: "cache: {*ttll : 1m}\n", want: `line 2: cache has the unknown key "ttll"; it takes ttl, stale_if_error and revalidate`},
		{name: "cache's alias of <<", document: "base: {c: &c {ttl: 1m}}\ncache: {*m : *c}\n", want: `line 3: cache has the unknown key "<<"; it takes ttl, stale_if_error and revalidate`},
	} {
		document := names + test.document
		var got aliasKeyBlocks
		err := decodeKnown(document, &got)
		switch {
		case test.want == "" && err != nil:
			t.Errorf("%s: %v\n%s", test.name, err, document)
			continue
		case test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)):
			t.Errorf("%s: error %v, want %q\n%s", test.name, err, test.want, document)
		}
		var want aliasKeyOracle
		wantErr := decodeKnown(document, &want)
		if test.unswitched {
			continue
		}
		// yaml.v3's verdict is the authority, and so are the values it
		// decodes.
		if (err == nil) != (wantErr == nil) {
			t.Errorf("%s: error %v, and yaml.v3 alone says %v\n%s", test.name, err, wantErr, document)
			continue
		}
		if err != nil {
			continue
		}
		if !sameBlock(got.OTLP, want.OTLP) || !sameBlock(got.Auth, want.Auth) || !sameBlock(got.Cache, want.Cache) {
			t.Errorf("%s: decoded %+v %+v %+v, and yaml.v3 alone %+v %+v %+v", test.name, got.OTLP, got.Auth, got.Cache, want.OTLP, want.Auth, want.Cache)
		}
		if !strings.HasPrefix(test.name, "request") {
			continue
		}
		request := *got.Request
		if request.PathSet != test.pathSet || request.BodySet != test.bodySet {
			t.Errorf("%s: path set %v and body set %v, want %v and %v", test.name, request.PathSet, request.BodySet, test.pathSet, test.bodySet)
		}
		// Which keys yaml.v3 decodes, merged in or not, is what is set.
		var keys struct {
			Request map[string]any `yaml:"request"`
		}
		if err := yaml.Unmarshal([]byte(document), &keys); err != nil {
			t.Fatal(err)
		}
		_, path := keys.Request["path"]
		_, body := keys.Request["body"]
		// The order of the keys is not yaml.v3's to say (keyorder_test.go).
		request.PathSet, request.BodySet, request.Order = false, false, nil
		if path != test.pathSet || body != test.bodySet || !reflect.DeepEqual(plainRequest(request), *want.Request) {
			t.Errorf("%s: request %+v, and yaml.v3 alone %+v with path %v and body %v", test.name, request, *want.Request, path, body)
		}
	}
}

// sameBlock reports whether a block decoded with its own UnmarshalYAML holds
// what yaml.v3 alone decodes into its plain twin.
func sameBlock[T, P any](got *T, want *P) bool {
	if got == nil || want == nil {
		return got == nil && want == nil
	}
	converted, _ := reflect.ValueOf(want).Convert(reflect.TypeOf(got)).Interface().(*T)
	return converted != nil && reflect.DeepEqual(*got, *converted)
}
