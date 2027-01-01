package httpkind

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/connector"
)

// Every escape an API may write comes out as the JSON package would write the text it stands for:
// what is passed on is spelled as a rebuilt answer is, so nothing that reads it later, such as an
// ask holding its answer to a size, sees a longer answer than before.
func TestAPassedAnswerSpellsItsTextsPlainly(t *testing.T) {
	for raw, want := range map[string]string{
		`"\u0434\u0430"`:              `"да"`,
		`"a\/b"`:                      `"a/b"`,
		`"\u0041\u005a"`:              `"AZ"`,
		`"\ud834\udd1e"`:              `"𝄞"`,
		`"\uD834\uDD1E"`:              `"𝄞"`,
		`"\ud800"`:                    "\"\ufffd\"",
		`"\ud800x"`:                   "\"\ufffdx\"",
		`"\ud800\u0041"`:              "\"\ufffdA\"",
		`"\udd1e\ud834"`:              "\"\ufffd\ufffd\"",
		`"\u0022\u005c\u002f"`:        `"\"\\/"`,
		`"\u000a\u000d\u0009"`:        `"\n\r\t"`,
		`"\u0008\u000c"`:              `"\b\f"`,
		`"\u0000\u001F\u007f"`:        "\"\\u0000\\u001f\x7f\"",
		`"\\u0041"`:                   `"\\u0041"`,
		`"\\\\u0041"`:                 `"\\\\u0041"`,
		`"\n\t\"\\"`:                  `"\n\t\"\\"`,
		`"<a href=\"x\">&amp;\u003c"`: `"<a href=\"x\">&amp;<"`,
		`{"\u006b":"\u0076","k2":1}`:  `{"k":"v","k2":1}`,
		`["\u00e9",1,"x\u00e9",null]`: `["é",1,"xé",null]`,
	} {
		body, err := answerBody([]byte(raw), 200, connector.HTTPDef{}, bearerForms(), 1<<20)
		require.NoError(t, err, raw)
		require.Equal(t, resultOpen+want+resultClose, string(body), raw)
		// And it is what the JSON package writes for the same value, where the two can be compared.
		var v any
		require.NoError(t, json.Unmarshal([]byte(raw), &v), raw)
		if _, object := v.(map[string]any); !object {
			plain, err := marshalPlain(v)
			require.NoError(t, err)
			require.Equal(t, string(plain), want, raw)
		}
	}
	// A list of a Cyrillic word, as an API that writes ASCII only sends it: a third of the bytes.
	var long strings.Builder
	long.WriteByte('[')
	for i := 0; i < 1000; i++ {
		if i > 0 {
			long.WriteByte(',')
		}
		long.WriteString(`"\u0434\u043e\u043c"`)
	}
	long.WriteByte(']')
	body, err := answerBody([]byte(long.String()), 200, connector.HTTPDef{}, bearerForms(), 1<<20)
	require.NoError(t, err)
	require.Len(t, body, len(resultOpen)+len(resultClose)+2+1000*len(`"дом"`)+999)
}

// A body is kept, by the cache for one, for as long as its answer is good: it holds no more
// memory than it is long, whatever space the API put around its values.
func TestAPassedAnswerHoldsNoMoreThanItIsLong(t *testing.T) {
	var pretty bytes.Buffer
	require.NoError(t, json.Indent(&pretty, issuesAnswer(256<<10), "", "    "))
	for name, raw := range map[string][]byte{
		"space inside":  []byte("[" + strings.Repeat(" ", 1<<20) + "1]"),
		"indented":      pretty.Bytes(),
		"long spelling": []byte(`"` + strings.Repeat(`\u0434`, 100000) + `"`),
		"as compact":    issuesAnswer(256 << 10),
	} {
		body, err := answerBody(raw, 200, connector.HTTPDef{}, bearerForms(), 50<<20)
		require.NoError(t, err, name)
		require.LessOrEqual(t, cap(body), len(body)+len(body)/8+64, "%s: %d bytes long, %d held", name, len(body), cap(body))
	}
}

// A credential may itself hold what JSON must escape or may escape: it is found however it stands.
func TestAPlainAnswerNeverCarriesAnAwkwardCredential(t *testing.T) {
	for _, secret := range []string{`ab"cd"ef-mark`, `ab\cd\\ef-mark`, `ab/cd+ef/mark=`, `nøkkel-ключ-鍵-mark`, `tok😀en-mark`, "tab\tand\nline-mark", `\u0061bc-mark`, `":"{[-mark`} {
		forms := redactions(Config{Auth: AuthBearer}, []byte(secret))
		basic := redactions(Config{Auth: AuthBasic, User: "svc"}, []byte(secret))
		asJSON, _ := json.Marshal(secret) // escapes <, > and & as well, beyond what it must
		plain, _ := marshalPlain(secret)
		var every strings.Builder
		for _, r := range secret {
			if r > 0xffff {
				hi, lo := utf16.EncodeRune(r)
				fmt.Fprintf(&every, `\u%04x\u%04x`, hi, lo)
			} else {
				fmt.Fprintf(&every, `\u%04X`, r)
			}
		}
		for name, c := range map[string]struct {
			raw   string
			forms []string
		}{
			"as JSON writes it": {`{"sent":` + string(asJSON) + `}`, forms},
			"written plainly":   {`{"sent":` + string(plain) + `}`, forms},
			"every one escaped": {`{"sent":"` + every.String() + `"}`, forms},
			"as a key":          {`{` + string(plain) + `:1}`, forms},
			"slashes escaped":   {`{"sent":` + strings.ReplaceAll(string(plain), "/", `\/`) + `}`, forms},
			"in basic sign-in":  {`{"sent":"` + strings.ReplaceAll(basic[len(basic)-1], "/", `\/`) + `"}`, basic},
		} {
			body, err := answerBody([]byte(c.raw), 200, connector.HTTPDef{}, c.forms, 1<<20)
			require.NoError(t, err, "%s, %s", secret, name)
			var back any
			require.NoError(t, json.Unmarshal(body, &back), "%s, %s", secret, name)
			for _, text := range texts(back) {
				for _, form := range c.forms {
					require.NotContains(t, text, form, "%s, %s", secret, name)
				}
			}
			require.Contains(t, strings.Join(texts(back), " "), credentialMark, "%s, %s: what stood there is marked", secret, name)
		}
	}
}

// texts are the keys and the text values of a value read from JSON.
func texts(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []any:
		var out []string
		for _, item := range x {
			out = append(out, texts(item)...)
		}
		return out
	case map[string]any:
		var out []string
		for k, val := range x {
			out = append(append(out, k), texts(val)...)
		}
		return out
	}
	return nil
}

// respelled writes body again token by token, each text as the JSON package writes it, keeping
// the order of keys and a key written twice. A body that is already spelled so comes back as it
// was. The two line separators are the one character this package writes shorter, as itself.
func respelled(t testing.TB, body []byte) string {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var out strings.Builder
	type level struct {
		object bool
		n      int
	}
	var stack []level
	before := func() {
		if len(stack) == 0 {
			return
		}
		top := &stack[len(stack)-1]
		switch {
		case top.object && top.n%2 == 1:
			out.WriteByte(':')
		case top.n > 0:
			out.WriteByte(',')
		}
		top.n++
	}
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch x := tok.(type) {
		case json.Delim:
			if x == '{' || x == '[' {
				before()
				stack = append(stack, level{object: x == '{'})
			} else {
				stack = stack[:len(stack)-1]
			}
			out.WriteRune(rune(x))
		case string:
			before()
			plain, err := marshalPlain(x)
			require.NoError(t, err)
			out.WriteString(strings.NewReplacer(`\\`, `\\`, `\u2028`, "\u2028", `\u2029`, "\u2029").Replace(string(plain)))
		case json.Number:
			before()
			out.WriteString(x.String())
		case bool:
			before()
			fmt.Fprint(&out, x)
		case nil:
			before()
			out.WriteString("null")
		}
	}
	return out.String()
}

func TestRespelledWritesABodyAsItWas(t *testing.T) {
	for _, body := range []string{`{"b":1,"a":[1.50,2e3,{"k":null,"k":true}],"t":"é\n\"\\u0041 ` + "\u2028" + `"}`, `[]`, `{}`, `"x"`, `[[],{},[{}]]`, `12`} {
		require.Equal(t, body, respelled(t, []byte(body)))
	}
}

// FuzzPassedAnswer holds the two ways of handling an answer to each other on whatever bytes an
// API may send, with credentials of every awkward kind:
//
//   - an answer is passed on only if it is one JSON value, which rebuilding also takes;
//
//   - a reader gets the same value either way, and the same spelling of every text, so a browser
//     does too: what is passed on is already spelled as the JSON package spells it;
//
//   - no form of the credential is in what is passed on;
//
//   - what is passed on holds no more memory than it is long.
//
//     go test ./internal/connector/httpkind -run '^$' -fuzz FuzzPassedAnswer -fuzztime 60s
func FuzzPassedAnswer(f *testing.F) {
	secrets := []string{answerToken, `ab"cd"ef-mark`, `ab\cd\\ef-mark`, `ab/cd+ef/mark=`, `nøkkel-ключ-mark`, `tok😀en-mark`, `\u0061bc-mark`}
	for i, seed := range []string{
		`{"a":1}`, `[1,2,{"b":"\u00e9\n"}]`, `"x"`, `{"a":"\ud834\udd1e"}`, `{"a":"\ud800"}`, `{"dup":1,"dup":[]}`,
		`{"sent":"Bearer ` + answerToken + `"}`, `{"sent":"mark\u002dtoken-mark-token"}`, `{"` + answerToken + `":1}`,
		`{"a":1}x`, `[1,`, ``, ` 12 `, `1e400`, "{\"t\":\"a\xffb\"}", `{"a":"\/\\\""}`, `{"m":"mark-token-mark-toke"}`,
		`{"s":"ab\u0022cd\u0022ef-mark"}`, `{"s":"ab\\cd\\\\ef-mark"}`, `{"s":"tok\ud83d\ude00en-mark"}`, `{"s":"\\u0061bc-mark"}`,
		`{"s":"c3ZjOm1hcmstdG9rZW4tbWFyay10b2tlbg\u003d\u003d"}`, "[\"\u2028\",\"\\u2029\"]", `{"\u006b":"\u0000\u001f"}`,
	} {
		f.Add([]byte(seed), uint8(i))
	}
	f.Fuzz(func(t *testing.T, raw []byte, which uint8) {
		secret := secrets[int(which)%len(secrets)]
		cfg := Config{Auth: AuthBearer}
		if which >= 128 {
			cfg = Config{Auth: AuthBasic, User: "svc"}
		}
		forms := redactions(cfg, []byte(secret))
		raw = bytes.TrimSpace(raw)
		body, ok := passed(bytes.Clone(raw), forms, 1<<20)
		if !ok {
			return
		}
		if cap(body) > len(body)+len(body)/8+64 {
			t.Fatalf("%d bytes long and %d held\n%q", len(body), cap(body), raw)
		}
		built, err := rebuilt(raw, 200, connector.HTTPDef{}, forms, 64<<20)
		if err != nil {
			t.Fatalf("passed on, and rebuilding it fails: %v\n%q", err, raw)
		}
		var a, b any
		da, db := json.NewDecoder(bytes.NewReader(body)), json.NewDecoder(bytes.NewReader(built))
		da.UseNumber()
		db.UseNumber()
		if err := da.Decode(&a); err != nil {
			t.Fatalf("what was passed on is not JSON: %v\n%q", err, body)
		}
		if err := db.Decode(&b); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("a reader gets two values\npassed:  %s\nrebuilt: %s", body, built)
		}
		if again := respelled(t, body); again != string(body) {
			t.Fatalf("a text is not spelled as the JSON package spells it\npassed:    %s\nrespelled: %s", body, again)
		}
		for _, text := range texts(a) {
			for _, form := range forms {
				if strings.Contains(text, form) {
					t.Fatalf("the credential was passed on\n%q", raw)
				}
			}
		}
	})
}
