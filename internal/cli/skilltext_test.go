package cli

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The CLI's skill, and the MCP skill's section on the CLI, name only commands and flags this CLI has:
// a skill that teaches a flag the CLI lacks sends an agent into a usage error (CLI skills design).

var (
	commandRe = regexp.MustCompile("dropshelf ([a-z][a-z-]*)(?: ([a-z][a-z-]*))?")
	flagRe    = regexp.MustCompile(`(?:^|[\s(` + "`" + `])--?([a-z][a-z-]*)`)
	helpFlag  = regexp.MustCompile(`(?m)^  -([a-z][a-z-]*)`)
	spanRe    = regexp.MustCompile("`([^`]+)`")
)

// helpFlags are the flags a command line prints under -h.
func helpFlags(t *testing.T, args ...string) map[string]bool {
	t.Helper()
	e := newTEnv(t)
	e.run(append(args, "-h")...)
	out := map[string]bool{}
	for _, m := range helpFlag.FindAllStringSubmatch(e.err.String(), -1) {
		out[m[1]] = true
	}
	return out
}

// codeOf is the text's code: inline `spans` and the lines of fenced blocks, which is what an agent
// runs; prose such as "the dropshelf instance" is not a command line.
func codeOf(text string) []string {
	var out []string
	fenced := false
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fenced = !fenced
			continue
		}
		if fenced {
			out = append(out, line)
			continue
		}
		for _, m := range spanRe.FindAllStringSubmatch(line, -1) {
			out = append(out, m[1])
		}
	}
	return out
}

func checkCLIText(t *testing.T, where, text string) {
	t.Helper()
	for _, line := range codeOf(text) {
		for _, m := range commandRe.FindAllStringSubmatch(line, -1) {
			cmd := m[1]
			_, ok := commands[cmd]
			require.True(t, ok, "%s names dropshelf %s, which is no command: %q", where, cmd, line)
			flags := helpFlags(t, cmd)
			if m[2] != "" {
				for f := range helpFlags(t, cmd, m[2]) {
					flags[f] = true
				}
			}
			for _, f := range flagRe.FindAllStringSubmatch(line[strings.Index(line, m[0]):], -1) {
				require.True(t, flags[f[1]], "%s names dropshelf %s ... -%s, which that command does not take: %q", where, cmd, f[1], line)
			}
		}
	}
}

// withoutJS is text without its ```js blocks: a page's script names dropshelf as a module, not as a
// command.
func withoutJS(text string) string {
	var out []string
	skip := false
	for _, line := range strings.Split(text, "\n") {
		switch {
		case skip:
			skip = strings.TrimSpace(line) != "```"
		case strings.TrimSpace(line) == "```js":
			skip = true
		default:
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

func TestTheSkillsNameOnlyRealCommandsAndFlags(t *testing.T) {
	checkCLIText(t, "the CLI skill", withoutJS(string(skillMD)))
	for _, r := range skillRefs {
		checkCLIText(t, "the CLI skill's "+r.Name, withoutJS(string(r.Body)))
	}
	mcp, err := os.ReadFile("../../skills/dropshelf/SKILL.md")
	require.NoError(t, err)
	section := string(mcp)[strings.Index(string(mcp), "## With the CLI"):]
	section = section[:strings.Index(section[3:], "\n## ")+3]
	checkCLIText(t, "the MCP skill's CLI section", section)
}

func TestTheSkillsFrontmatter(t *testing.T) {
	s := string(skillMD)
	require.True(t, strings.HasPrefix(s, "---\nname: dropshelf-cli\ndescription: "))
	head := s[4 : strings.Index(s[4:], "\n---\n")+4]
	lines := strings.Split(head, "\n")
	require.Len(t, lines, 2, "only name and description")
	desc := strings.TrimPrefix(lines[1], "description: ")
	require.Less(t, len(desc), 1024)
	require.NotContains(t, desc, "<")
	require.NotContains(t, desc, ">")
	require.NotContains(t, s, "\u2014")
}

// Both skills teach settling conflicts in one pull: one pull per file never finishes when two files
// conflict (TestPullSettlesSeveralConflictsInOneRun).
func TestTheSkillsSettleConflictsInOnePull(t *testing.T) {
	mcp, err := os.ReadFile("../../skills/dropshelf/SKILL.md")
	require.NoError(t, err)
	for where, text := range map[string]string{"the CLI skill": string(skillMD), "the MCP skill": string(mcp)} {
		require.Contains(t, text, "in one `dropshelf pull`", where)
	}
}

// The CLI's skill teaches the feedback loop and sharing (design 2026-11-14 section 1.7); the test
// above checks every command and flag it names against the CLI.
func TestTheSkillTeachesFeedbackAndSharing(t *testing.T) {
	text := string(skillMD)
	for _, want := range []string{"dropshelf comments", "--resolve", "dropshelf comments reply", "dropshelf share", "--can edit",
		"## Feedback", "## Sharing", `{"error"`} {
		require.Contains(t, text, want)
	}
}
