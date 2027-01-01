package httpkind

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/connector"
)

const answerToken = "mark-token-mark-token"

func bearerForms() []string {
	return redactions(Config{Auth: AuthBearer}, []byte(answerToken))
}

// An answer a call does not narrow is passed on without being built: its keys stay in the API's
// order and its numbers as written, the space between values goes, and every text is written
// plainly, as a rebuilt answer has it.
func TestAPlainAnswerIsPassedOnAsTheAPIWroteIt(t *testing.T) {
	raw := []byte("{ \"b\": 1,\n  \"a\": [1.50, 2e3, 12345678901234567890],\n  \"t\": \"line\\nbreak \\\"q\\\" \\u00e9 é\",\n  \"n\": null }")
	body, err := answerBody(raw, 200, connector.HTTPDef{}, bearerForms(), 1<<20)
	require.NoError(t, err)
	require.Equal(t, `{"result":{"b":1,"a":[1.50,2e3,12345678901234567890],"t":"line\nbreak \"q\" é é","n":null}}`, string(body))
}

// Passing an answer on builds nothing out of it: the work does not grow with how many values the
// answer holds, which is what keeps a large answer from taking many times its size in memory.
func TestAPlainAnswerIsNotBuiltInMemory(t *testing.T) {
	raw := issuesAnswer(1 << 20)
	forms := bearerForms()
	allocs := testing.AllocsPerRun(5, func() {
		if _, err := answerBody(raw, 200, connector.HTTPDef{}, forms, 50<<20); err != nil {
			t.Fatal(err)
		}
	})
	require.Less(t, allocs, 50.0, "a megabyte of issues, some 2700 of them")
}

// The credential is taken out of an answer that is passed on too, however the API spelled it and
// wherever it stands: such an answer is not passed on as written.
func TestAPlainAnswerNeverCarriesTheCredential(t *testing.T) {
	basic := redactions(Config{Auth: AuthBasic, User: "svc"}, []byte(answerToken))
	sent := base64.StdEncoding.EncodeToString([]byte("svc:" + answerToken))
	var spelled strings.Builder
	for _, r := range answerToken {
		fmt.Fprintf(&spelled, `\u%04x`, r)
	}
	for name, c := range map[string]struct {
		raw   string
		forms []string
	}{
		"in a value":            {`{"you sent":"Bearer ` + answerToken + `"}`, bearerForms()},
		"in a key":              {`{"` + answerToken + `":true}`, bearerForms()},
		"deep in a list":        {`{"a":[1,[2,{"b":["x ` + answerToken + ` y"]}]]}`, bearerForms()},
		"every letter escaped":  {`{"sent":"` + spelled.String() + `"}`, bearerForms()},
		"one letter escaped":    {`{"sent":"` + strings.Replace(answerToken, "-", `\u002d`, 1) + `"}`, bearerForms()},
		"an escaped key":        {`{"` + strings.Replace(answerToken, "m", `\u006d`, 1) + `":1}`, bearerForms()},
		"beside another escape": {`{"sent":"line\n` + answerToken + `"}`, bearerForms()},
		"as basic sign-in":      {`{"authorization":"Basic ` + sent + `"}`, basic},
		"as basic, escaped":     {`{"authorization":"Basic ` + strings.Replace(sent, "=", `\u003d`, 1) + `"}`, basic},
		"the whole answer":      {`"` + answerToken + `"`, bearerForms()},
	} {
		body, err := answerBody([]byte(c.raw), 200, connector.HTTPDef{}, c.forms, 1<<20)
		require.NoError(t, err, name)
		var back any
		require.NoError(t, json.Unmarshal(body, &back), name)
		plain, _ := json.Marshal(back)
		require.NotContains(t, string(plain), answerToken, name)
		require.NotContains(t, string(plain), sent, name)
		require.Contains(t, string(plain), credentialMark, "%s: what stood there is marked", name)
	}
}

// Whichever way an answer is handled, a page reads the same value from it.
func TestAPassedAnswerReadsAsARebuiltOne(t *testing.T) {
	for _, raw := range []string{
		`{}`, `[]`, `null`, `true`, `12`, `-0`, `1E5`, `"text"`, `""`,
		`{"a":{"b":{"c":[1,2,{"d":null}]}}}`,
		`[{"id":1,"t":"é ✓ 𝄞"},{"id":2,"t":"\ud834\udd1e \u00e9"}]`,
		`{"html":"<a href=\"x\">&amp;</a>","slash":"a\/b","tab":"a\tb"}`,
		`{"dup":1,"dup":2}`,
		`{"lone":"\ud800"}`,
		" \n\t[ 1 , 2 ]\r\n ",
		`{"big":123456789012345678901234567890,"small":0.000000000000000000001,"exp":1e400}`,
		string(issuesAnswer(4 << 10)),
	} {
		passed, err := answerBody([]byte(strings.TrimSpace(raw)), 200, connector.HTTPDef{}, bearerForms(), 1<<20)
		require.NoError(t, err, raw)
		built, err := rebuilt([]byte(strings.TrimSpace(raw)), 200, connector.HTTPDef{}, bearerForms(), 1<<20)
		require.NoError(t, err, raw)
		var a, b any
		da, db := json.NewDecoder(bytes.NewReader(passed)), json.NewDecoder(bytes.NewReader(built))
		da.UseNumber()
		db.UseNumber()
		require.NoError(t, da.Decode(&a), raw)
		require.NoError(t, db.Decode(&b), raw)
		require.Equal(t, b, a, raw)
	}
}

// What cannot be passed on as written is handled as before, and fails as before.
func TestAnAnswerThatCannotBePassedOn(t *testing.T) {
	plain := connector.HTTPDef{}
	// No answer at all is null.
	body, err := answerBody(nil, 204, plain, bearerForms(), 1<<20)
	require.NoError(t, err)
	require.Equal(t, `{"result":null}`, string(body))

	// Not one JSON value: text, two values, a value cut short.
	for _, raw := range []string{`hello`, `{"a":1} {"b":2}`, `{"a":1}x`, `{"a":[1,2`, `{"a":"unclosed`, `{"a":1,}`, `[1 2]`, `{"a":"bad \x escape"}`} {
		_, err := answerBody([]byte(raw), 207, plain, bearerForms(), 1<<20)
		var ue *connector.UpstreamError
		require.ErrorAs(t, err, &ue, raw)
		require.Equal(t, connector.UpstreamNotJSON, ue.Code, raw)
		require.Equal(t, 207, ue.Status, raw)
	}

	// Larger than the source allows, counted as it is sent.
	_, err = answerBody([]byte(`"`+strings.Repeat("x", 200)+`"`), 200, plain, bearerForms(), 100)
	require.ErrorIs(t, err, connector.ErrTooLarge)
	body, err = answerBody([]byte(`"`+strings.Repeat("x", 98)+`"`), 200, plain, bearerForms(), 100)
	require.NoError(t, err, "exactly at the limit")
	require.Len(t, body, 100+len(`{"result":}`))

	// An answer that only looks too large as the API spelled it fits once it is written plainly.
	long := `"` + strings.Repeat(`\u0041`, 50) + `"`
	body, err = answerBody([]byte(long), 200, plain, bearerForms(), 100)
	require.NoError(t, err)
	require.Equal(t, `{"result":"`+strings.Repeat("A", 50)+`"}`, string(body))

	// Bytes that are not text are written as the mark for them, as a rebuilt answer has them.
	broken := []byte("{\"t\":\"a\xffb\"}")
	body, err = answerBody(broken, 200, plain, bearerForms(), 1<<20)
	require.NoError(t, err)
	require.Equal(t, "{\"result\":{\"t\":\"a\ufffdb\"}}", string(body))

	// A source that signs in with nothing has nothing to take out, and its answers pass too.
	body, err = answerBody([]byte(`{"z":1,"a":"\u0041"}`), 200, plain, nil, 1<<20)
	require.NoError(t, err)
	require.Equal(t, `{"result":{"z":1,"a":"A"}}`, string(body))
}

// issuesAnswer is an answer of about size bytes as an issue tracker would give it: an envelope
// around a list of objects whose texts hold line breaks and quotes, so they arrive escaped.
func issuesAnswer(size int) []byte {
	var b bytes.Buffer
	b.WriteString(`{"items":[`)
	for i := 0; b.Len() < size; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"id":%d,"title":"Issue %d: the \"export\" button does nothing","state":"open","assignee":"kari@example.com",`+
			`"labels":["bug","p2"],"created":"2026-12-01T10:00:00Z","updated":"2026-12-24T10:00:00Z",`+
			`"body":"Steps to reproduce:\n1. Open the report.\n2. Press \"Export\".\n\nNothing is downloaded, and the page says nothing.\n",`+
			`"votes":%d,"address":"https://tracker.example.com/issues/%d"}`, i, i, i%17, i)
	}
	b.WriteString(`],"total":12345}`)
	return b.Bytes()
}

// BenchmarkAnswerBody measures turning an API's answer into a run's body: the time, and above all
// the memory, since a source's calls run side by side.
//
//   - whole is an answer passed on as it is, and rebuilt is the same answer built into a value and
//     written again, which is what every answer cost before answers were passed on;
//
//   - indented is an answer the API wrote with line breaks and spaces;
//
//   - echoed is an answer that holds the credential, which is looked for and then rebuilt;
//
//   - narrowed is an answer a call takes a part of, which is always rebuilt.
//
//     go test ./internal/connector/httpkind -run '^$' -bench AnswerBody -benchmem
func BenchmarkAnswerBody(b *testing.B) {
	redact := bearerForms()
	narrow := connector.HTTPDef{Pick: "items", Fields: []string{"id", "title", "state"}}
	for _, size := range []int{64 << 10, 1 << 20, 8 << 20} {
		raw := issuesAnswer(size)
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, raw, "", "  "); err != nil {
			b.Fatal(err)
		}
		echoed := append(bytes.TrimSuffix(bytes.Clone(raw), []byte("}")), []byte(`,"sent":"Bearer `+answerToken+`"}`)...)
		for _, c := range []struct {
			name string
			raw  []byte
			run  func(raw []byte) ([]byte, error)
		}{
			{"whole", raw, func(raw []byte) ([]byte, error) { return answerBody(raw, 200, connector.HTTPDef{}, redact, 50<<20) }},
			{"rebuilt", raw, func(raw []byte) ([]byte, error) { return rebuilt(raw, 200, connector.HTTPDef{}, redact, 50<<20) }},
			{"indented", pretty.Bytes(), func(raw []byte) ([]byte, error) { return answerBody(raw, 200, connector.HTTPDef{}, redact, 50<<20) }},
			{"echoed", echoed, func(raw []byte) ([]byte, error) { return answerBody(raw, 200, connector.HTTPDef{}, redact, 50<<20) }},
			{"narrowed", raw, func(raw []byte) ([]byte, error) { return answerBody(raw, 200, narrow, redact, 50<<20) }},
		} {
			b.Run(fmt.Sprintf("%s/%dKiB", c.name, size>>10), func(b *testing.B) {
				b.SetBytes(int64(len(c.raw)))
				b.ReportAllocs()
				for b.Loop() {
					if _, err := c.run(c.raw); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
