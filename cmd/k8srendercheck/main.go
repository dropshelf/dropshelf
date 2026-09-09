// Command k8srendercheck renders the Kubernetes overlays and asserts the values spec 13.2 fixes in
// what came out. "make k8s-render" runs it, and Task 15's CI job runs that target, so this is the
// whole of what automated checking ever enforces about these manifests.
//
// Rendering alone proves almost nothing: a Deployment with no security context, no probes and no
// resource requests is valid YAML and renders happily. The assertions live in internal/k8scheck,
// which reads rendered bytes and knows nothing about kubectl, so its own correctness is checked by
// hermetic tests rather than by a person's memory of having tried a bad manifest once.
//
// Usage: k8srendercheck [overlay ...]; the two overlays of deploy/k8s are the default. kubectl is
// the only external requirement, since it renders these overlays with its built-in kustomize.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"

	"github.com/dropshelf/dropshelf/internal/k8scheck"
)

var defaultOverlays = []string{
	"deploy/k8s/overlays/postgres",
	"deploy/k8s/overlays/sqlite",
}

func main() {
	overlays := os.Args[1:]
	if len(overlays) == 0 {
		overlays = defaultOverlays
	}
	if err := run(overlays); err != nil {
		fmt.Fprintf(os.Stderr, "%s\n", err)
		os.Exit(1)
	}
	if len(overlays) == 2 {
		fmt.Println("both overlays render")
	} else {
		fmt.Printf("%d overlays render\n", len(overlays))
	}
}

func run(overlays []string) error {
	if _, err := exec.LookPath("kubectl"); err != nil {
		return errors.New("k8s-render FAILED: kubectl is not on PATH; it renders these overlays with its " +
			"built-in kustomize, so no separate binary is needed, but kubectl itself is")
	}

	failed := false
	for _, overlay := range overlays {
		rendered, err := render(overlay)
		if err != nil {
			return fmt.Errorf("k8s-render FAILED: %s: %w", overlay, err)
		}
		result, err := k8scheck.Check(rendered)
		if err != nil {
			return fmt.Errorf("k8s-render FAILED: %s: %w", overlay, err)
		}
		if result.OK() {
			fmt.Printf("%s: renders, %d values match\n", overlay, result.Passed)
			continue
		}
		failed = true
		total := result.Passed + len(result.Failures)
		fmt.Fprintf(os.Stderr, "k8s-render FAILED: %s: %d of %d values are wrong:\n",
			overlay, len(result.Failures), total)
		for _, f := range result.Failures {
			fmt.Fprintf(os.Stderr, "  %s\n", f)
		}
	}
	if failed {
		return errors.New("k8s-render FAILED: the rendered manifests do not carry the spec 13.2 values")
	}
	return nil
}

func render(overlay string) ([]byte, error) {
	cmd := exec.Command("kubectl", "kustomize", overlay)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("kubectl kustomize failed: %w", err)
	}
	return out, nil
}
