package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// dropshelf skills (CLI skills design): the CLI's own skill, dropshelf-cli, for the agents on this
// machine. It shows where each agent reads it and what is there, installs and refreshes this CLI's
// copy, prints it, and removes it. At a terminal it asks before it writes; without one it never asks.

func init() {
	commands["skills"] = command{(*app).skills, "the dropshelf-cli skill for your agents: skills [status | install | upgrade | show [reference] | remove] [--agent ids] [--yes]"}
}

// A skillResult is what happened, or would happen, to the copy in one skills folder.
type skillResult struct {
	Folder string     `json:"folder"`
	Agents []string   `json:"agents"`
	State  skillState `json:"state"`
	Reason string     `json:"reason,omitempty"`
}

func (a *app) skills(args []string) error {
	sub, rest := a.subcommand(args)
	switch sub {
	case "", "status":
		return a.skillsStatus(rest)
	case "install":
		return a.skillsInstall(rest)
	case "upgrade":
		return a.skillsUpgrade(rest)
	case "show":
		return a.skillsShow(rest)
	case "remove":
		return a.skillsRemove(rest)
	}
	return usage("unknown skills command %q: skills, skills install, skills upgrade, skills show, skills remove", sub)
}

// skillsShow prints the skill, or one of its references by name, for an agent that reads the skill
// from the CLI instead of from a folder.
func (a *app) skillsShow(args []string) error {
	fs := a.flags("skills show")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	var names []string
	for _, r := range skillRefs {
		names = append(names, r.Name)
	}
	switch {
	case len(pos) == 0:
		_, err := a.env.Stdout.Write(skillMD)
		return err
	case len(pos) == 1:
		for _, r := range skillRefs {
			if r.Name == pos[0] || r.Path == pos[0] {
				_, err := a.env.Stdout.Write(r.Body)
				return err
			}
		}
	}
	return usage("skills show takes nothing, for the skill, or one of its references: %s", strings.Join(names, ", "))
}

func (a *app) skillsStatus(args []string) error {
	fs := a.flags("skills")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	type row struct {
		ID      string     `json:"id"`
		Name    string     `json:"name"`
		Found   bool       `json:"found"`
		Folder  string     `json:"folder"`
		State   skillState `json:"state"`
		Version string     `json:"version,omitempty"`
	}
	var rows []row
	var text strings.Builder
	for _, x := range agents {
		folder := x.folder(a)
		state, version := a.copyState(folder)
		rows = append(rows, row{x.ID, x.Name, x.found(a), folder, state, version})
		found := "not found"
		if x.found(a) {
			found = "found"
		}
		desc := string(state)
		if version != "" {
			desc += " (" + version + ")"
		}
		fmt.Fprintf(&text, "%-12s %-10s %s  %s\n", x.Name, found, desc, folder)
	}
	return a.out(map[string]any{"agents": rows, "version": a.env.Version}, strings.TrimRight(text.String(), "\n"))
}

// skillFlags are install's and remove's: --agent, --yes, and install's --force. ids are the agents
// --agent names, or, without it, those that all (every agent, for remove) or the found ones (for
// install) stand for.
func (a *app) skillFlags(name string, args []string, force, all bool) (ids []string, yes, forced bool, err error) {
	fs := a.flags(name)
	agentList := fs.String("agent", "", "only these agents, comma-separated: claude-code, codex, cursor, opencode")
	y := fs.Bool("yes", false, "do it without asking")
	var f *bool
	if force {
		f = fs.Bool("force", false, "also replace a copy that was edited, that a newer CLI wrote, or that is not this CLI's")
	}
	if _, err := parse(fs, args); err != nil {
		return nil, false, false, err
	}
	if *agentList != "" {
		for _, id := range strings.Split(*agentList, ",") {
			id = strings.TrimSpace(id)
			if _, ok := agentByID(id); !ok {
				return nil, false, false, usage("unknown agent %q: the agents are claude-code, codex, cursor and opencode", id)
			}
			ids = append(ids, id)
		}
	} else {
		list := agents
		if !all {
			list = a.foundAgents()
		}
		for _, x := range list {
			ids = append(ids, x.ID)
		}
	}
	return ids, *y, f != nil && *f, nil
}

func agentNames(ids []string) string {
	var names []string
	for _, id := range ids {
		if x, ok := agentByID(id); ok {
			names = append(names, x.Name)
		}
	}
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// askYesNo asks a question on stderr and reads one line: an empty line or y/yes is yes, anything else
// no. End of input with nothing typed is no answer at all, which a caller must not take as yes.
//
// Ctrl-C (the run's context ending) is no answer too: the read goes on in the background, and the
// question returns at once rather than waiting for an Enter that would read as yes.
func (a *app) askYesNo(question string) (yes, answered bool) {
	_, _ = fmt.Fprint(a.env.Stderr, question)
	type reply struct {
		line string
		err  error
	}
	got := make(chan reply, 1)
	go func() {
		line, err := a.input().ReadString('\n')
		got <- reply{line, err}
	}()
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	var line string
	select {
	case r := <-got:
		if r.err != nil && r.line == "" {
			_, _ = fmt.Fprintln(a.env.Stderr)
			return false, false
		}
		line = r.line
	case <-ctx.Done():
		_, _ = fmt.Fprintln(a.env.Stderr)
		return false, false
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "", "y", "yes":
		return true, true
	}
	return false, true
}

func (a *app) notAsRoot(command string) error {
	return failure("this runs as root under sudo, and a skill written now would be root's in your home: run dropshelf %s without sudo", command)
}

func (a *app) skillsInstall(args []string) error {
	ids, yes, force, err := a.skillFlags("skills install", args, true, false)
	if err != nil {
		return err
	}
	if a.sudoed() {
		return a.notAsRoot("skills install")
	}
	if len(ids) == 0 {
		return a.out(map[string]any{"installed": []skillResult{}},
			"No supported agent was found on this machine (Claude Code, Codex, Cursor, OpenCode). dropshelf skills show prints the skill for any other agent.")
	}
	if !yes {
		if !a.env.IsTerminal {
			return usage("this would install the dropshelf-cli skill for %s; without a terminal to ask at, run dropshelf skills install --yes", agentNames(ids))
		}
		ok, answered := a.askYesNo(fmt.Sprintf("Install the dropshelf-cli skill for %s? [Y/n] ", agentNames(ids)))
		if !ok || !answered {
			return a.out(map[string]any{"installed": []skillResult{}}, "Nothing was installed.")
		}
	}
	done, skipped, err := a.installSkills(ids, force)
	a.reportSkills(done, skipped)
	if err != nil {
		return err
	}
	return a.out(map[string]any{"installed": done, "skipped": skipped}, "")
}

// installSkills writes this CLI's skill for the agents with these ids: once per folder, over a copy
// that is missing or older (or current, which is left as it is); an edited, newer or not-ours copy
// only with force. A folder it cannot write is an error after the others are done.
func (a *app) installSkills(ids []string, force bool) (done, skipped []skillResult, err error) {
	var errs []string
	for _, t := range a.skillTargets(ids) {
		state, _ := a.copyState(t.Folder)
		r := skillResult{Folder: t.Folder, Agents: t.Agents, State: state}
		switch {
		case state == stateCurrent:
			r.Reason = "already current"
			done = append(done, r)
			continue
		case (state == stateEdited || state == stateNewer || state == stateNotOurs) && !force:
			r.Reason = "the copy there is " + string(state) + "; --force replaces it"
			skipped = append(skipped, r)
			continue
		}
		if werr := a.writeCopy(t.Folder); werr != nil {
			errs = append(errs, werr.Error())
			r.Reason = werr.Error()
			skipped = append(skipped, r)
			continue
		}
		r.State = stateCurrent
		r.Reason = "installed"
		done = append(done, r)
	}
	if len(errs) > 0 {
		err = failure("the skill could not be written: %s", strings.Join(errs, "; "))
	}
	return done, skipped, err
}

// refreshSkills rewrites this CLI's older copies, in every agent's folder, and nothing else.
func (a *app) refreshSkills() ([]skillResult, error) {
	var ids []string
	for _, x := range agents {
		ids = append(ids, x.ID)
	}
	var done []skillResult
	var errs []string
	for _, t := range a.skillTargets(ids) {
		if state, _ := a.copyState(t.Folder); state != stateOlder {
			continue
		}
		if err := a.writeCopy(t.Folder); err != nil {
			errs = append(errs, err.Error())
			continue
		}
		done = append(done, skillResult{Folder: t.Folder, Agents: t.Agents, State: stateCurrent, Reason: "refreshed"})
	}
	if len(errs) > 0 {
		return done, failure("the skill could not be refreshed: %s", strings.Join(errs, "; "))
	}
	return done, nil
}

// reportSkills says on stderr what was written and what was skipped, and that an agent may need a
// restart to see a new skill.
func (a *app) reportSkills(done, skipped []skillResult) {
	wrote := false
	for _, r := range done {
		if r.Reason == "installed" || r.Reason == "refreshed" {
			wrote = true
			a.note("%s the dropshelf-cli skill for %s in %s.", capitalize(r.Reason), agentNames(r.Agents), r.Folder)
		}
	}
	for _, r := range skipped {
		a.note("Left %s for %s: %s.", r.Folder, agentNames(r.Agents), r.Reason)
	}
	if wrote {
		a.note("The agent may need a restart, or /reload-skills in Claude Code, to pick it up.")
	}
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func (a *app) skillsUpgrade(args []string) error {
	fs := a.flags("skills upgrade")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	if a.sudoed() {
		return a.notAsRoot("skills upgrade")
	}
	done, err := a.refreshSkills()
	if a.json && err != nil {
		return detailed(err, map[string]any{"refreshed": done})
	}
	if a.json {
		if oerr := a.out(map[string]any{"refreshed": done}, ""); oerr != nil {
			return oerr
		}
	} else {
		a.reportSkills(done, nil)
	}
	return err
}

func (a *app) skillsRemove(args []string) error {
	ids, yes, _, err := a.skillFlags("skills remove", args, false, true)
	if err != nil {
		return err
	}
	if a.sudoed() {
		return a.notAsRoot("skills remove")
	}
	var ours []target
	for _, t := range a.skillTargets(ids) {
		if st, _ := a.copyState(t.Folder); st != stateNone && st != stateNotOurs {
			ours = append(ours, t)
		}
	}
	if len(ours) == 0 {
		return a.out(map[string]any{"removed": []skillResult{}}, "There is no copy of the dropshelf-cli skill this CLI installed.")
	}
	var names []string
	for _, t := range ours {
		for _, id := range a.readersOf(t.Folder, t.Agents) {
			if !slices.Contains(names, id) {
				names = append(names, id)
			}
		}
	}
	if !yes {
		if !a.env.IsTerminal {
			return usage("this would remove the dropshelf-cli skill for %s; without a terminal to ask at, run dropshelf skills remove --yes", agentNames(names))
		}
		if ok, answered := a.askYesNo(fmt.Sprintf("Remove the dropshelf-cli skill for %s? [Y/n] ", agentNames(names))); !ok || !answered {
			return a.out(map[string]any{"removed": []skillResult{}}, "Nothing was removed.")
		}
	}
	var removed []skillResult
	for _, t := range ours {
		if err := a.removeCopy(t.Folder); err != nil {
			return err
		}
		readers := a.readersOf(t.Folder, t.Agents)
		removed = append(removed, skillResult{Folder: t.Folder, Agents: readers, State: stateNone, Reason: "removed"})
		a.note("Removed the dropshelf-cli skill for %s from %s.", agentNames(readers), t.Folder)
	}
	return a.out(map[string]any{"removed": removed}, "")
}
