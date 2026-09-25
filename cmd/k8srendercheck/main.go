// Command k8srendercheck renders the Kubernetes overlays and the Helm chart and asserts the values
// spec 13.2 fixes in what came out. "make k8s-render" runs it, and CI runs that target, so this is
// the whole of what automated checking ever enforces about these manifests.
//
// Rendering alone proves almost nothing: a Deployment with no security context, no probes and no
// resource requests is valid YAML and renders happily. The assertions live in internal/k8scheck,
// which reads rendered bytes and knows nothing about kubectl or helm, so its own correctness is
// checked by hermetic tests rather than by a person's memory of having tried a bad manifest once.
//
// The chart is a second rendering of the same decisions as the overlays, and this command is what
// keeps the two from drifting: one set of assertions, run over both.
//
// Usage: k8srendercheck [target ...]; a target is an overlay directory or "chart:<values file>".
// The two overlays and the two chart shapes are the default. kubectl and helm are the external
// requirements.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/dropshelf/dropshelf/internal/k8scheck"
)

const chartDir = "charts/dropshelf"

var defaultTargets = []string{
	"deploy/k8s/overlays/postgres",
	"deploy/k8s/overlays/sqlite",
	"chart:" + chartDir + "/render-values/postgres.yaml",
	"chart:" + chartDir + "/render-values/sqlite.yaml",
}

func main() {
	targets := os.Args[1:]
	if len(targets) == 0 {
		targets = defaultTargets
	}
	if err := run(targets); err != nil {
		fmt.Fprintf(os.Stderr, "%s\n", err)
		os.Exit(1)
	}
	fmt.Printf("%d targets render\n", len(targets))
}

func run(targets []string) error {
	if _, err := exec.LookPath("kubectl"); err != nil {
		return errors.New("k8s-render FAILED: kubectl is not on PATH; it renders the overlays with its " +
			"built-in kustomize, so no separate binary is needed, but kubectl itself is")
	}
	if _, err := exec.LookPath("helm"); err != nil {
		return errors.New("k8s-render FAILED: helm is not on PATH; it renders charts/dropshelf for the " +
			"same assertions the overlays get")
	}

	failed := false
	for _, target := range targets {
		rendered, opts, err := render(target)
		if err != nil {
			return fmt.Errorf("k8s-render FAILED: %s: %w", target, err)
		}
		result, err := k8scheck.CheckWith(rendered, opts)
		if err != nil {
			return fmt.Errorf("k8s-render FAILED: %s: %w", target, err)
		}
		if result.OK() {
			fmt.Printf("%s: renders, %d values match\n", target, result.Passed)
			continue
		}
		failed = true
		total := result.Passed + len(result.Failures)
		fmt.Fprintf(os.Stderr, "k8s-render FAILED: %s: %d of %d values are wrong:\n",
			target, len(result.Failures), total)
		for _, f := range result.Failures {
			fmt.Fprintf(os.Stderr, "  %s\n", f)
		}
	}
	if failed {
		return errors.New("k8s-render FAILED: the rendered manifests do not carry the spec 13.2 values")
	}
	return nil
}

// render produces the manifest set for one target and says which shape the checker should expect.
// An overlay is rendered by kubectl and carries its Namespace; the chart is rendered by helm into
// the dropshelf namespace and carries none.
func render(target string) ([]byte, k8scheck.Options, error) {
	if values, ok := strings.CutPrefix(target, "chart:"); ok {
		cmd := exec.Command("helm", "template", "dropshelf", chartDir, "--namespace", "dropshelf", "-f", values)
		cmd.Stderr = os.Stderr
		out, err := cmd.Output()
		if err != nil {
			return nil, k8scheck.Options{}, fmt.Errorf("helm template failed: %w", err)
		}
		return out, k8scheck.Options{NamespaceObject: false}, nil
	}
	cmd := exec.Command("kubectl", "kustomize", target)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, k8scheck.Options{}, fmt.Errorf("kubectl kustomize failed: %w", err)
	}
	return out, k8scheck.Options{NamespaceObject: true}, nil
}
