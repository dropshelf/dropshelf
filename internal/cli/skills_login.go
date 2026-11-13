package cli

import (
	"fmt"
	"slices"
)

// loginSkills is login's part of the CLI skills design, run once a sign-in has succeeded and been
// stored. It refreshes this CLI's older copies without asking, then, for agents found with no copy
// that the person has not declined, installs (mode yes), stays quiet (mode no) or asks (mode ask):
// at a terminal it asks once and remembers a no per agent; without one it only names the command.
// Nothing here fails the sign-in: every problem is a line on stderr, and the answer is the map login
// reports under "skills".
func (a *app) loginSkills(mode string) map[string]any {
	report := map[string]any{"refreshed": []string{}, "installed": []string{}, "declined": []string{}, "skipped": []string{}, "errors": []string{}}
	var errs []string
	ids := func(rs []skillResult) []string {
		out := []string{}
		for _, r := range rs {
			out = append(out, r.Agents...)
		}
		return out
	}
	if a.sudoed() {
		a.note("Not touching agent skills as root under sudo; dropshelf skills install, run as you, installs the dropshelf-cli skill.")
		return report
	}
	refreshed, err := a.refreshSkills()
	report["refreshed"] = ids(refreshed)
	a.reportSkills(refreshed, nil)
	if err != nil {
		errs = append(errs, err.Error())
		a.note("%s", err.Error())
	}

	conf := a.readConfig()
	var lacking []string
	for _, x := range a.foundAgents() {
		if slices.Contains(conf.Skills.Declined, x.ID) {
			continue
		}
		if st, _ := a.copyState(x.folder(a)); st == stateNone {
			lacking = append(lacking, x.ID)
		}
	}
	install := false
	switch {
	case len(lacking) == 0 || mode == "no":
	case mode == "yes":
		install = true
	case !a.env.IsTerminal:
		a.note("dropshelf skills install --yes installs the dropshelf-cli skill for %s.", agentNames(lacking))
	default:
		yes, answered := a.askYesNo(fmt.Sprintf("Install the dropshelf-cli skill for %s? [Y/n] ", agentNames(lacking)))
		switch {
		case yes:
			install = true
		case answered:
			conf.Skills.Declined = append(conf.Skills.Declined, lacking...)
			if err := a.writeConfig(conf); err != nil {
				errs = append(errs, err.Error())
				a.note("Your answer could not be saved: %v", err)
			}
			report["declined"] = lacking
			a.note("Not installed. dropshelf skills install does it later.")
		}
	}
	if install {
		done, skipped, err := a.installSkills(lacking, false)
		a.reportSkills(done, skipped)
		var installed []skillResult
		for _, r := range done {
			if r.Reason == "installed" {
				installed = append(installed, r)
			}
		}
		report["installed"] = ids(installed)
		report["skipped"] = ids(skipped)
		if err != nil {
			errs = append(errs, err.Error())
		}
	}
	report["errors"] = append([]string{}, errs...)
	return report
}
