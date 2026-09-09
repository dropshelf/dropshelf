package k8scheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The fixtures are exactly what "kubectl kustomize" writes for the two overlays. Regenerate them
// after any change under deploy/k8s:
//
//	kubectl kustomize deploy/k8s/overlays/postgres > internal/k8scheck/testdata/render-postgres.yaml
//	kubectl kustomize deploy/k8s/overlays/sqlite   > internal/k8scheck/testdata/render-sqlite.yaml
//
// TestRenderedOverlaysCarryTheValues requires every assertion to hold on both fixtures, so a stale
// fixture announces itself here instead of quietly making the negative cases below vacuous, and
// every mutation asserts that the text it edits is present exactly once, so an edit that no longer
// applies fails rather than testing nothing.
var fixtures = []string{"render-postgres.yaml", "render-sqlite.yaml"}

func readFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}
	return string(b)
}

func TestRenderedOverlaysCarryTheValues(t *testing.T) {
	for _, name := range fixtures {
		t.Run(name, func(t *testing.T) {
			result, err := Check([]byte(readFixture(t, name)))
			if err != nil {
				t.Fatalf("Check: %v", err)
			}
			for _, f := range result.Failures {
				t.Errorf("unexpected failure: %s", f)
			}
			// A checker that asserts nothing would also report no failures, so the count of
			// assertions that held is part of the expectation.
			if result.Passed < 30 {
				t.Errorf("only %d assertions held; the checker has gone vacuous", result.Passed)
			}
		})
	}
}

// edit is one textual change to a rendered manifest set, the shape a real edit to the manifests
// arrives in after rendering.
type edit struct {
	from, to string
}

// expectation is a failure the mutation must produce.
type expectation struct {
	path     string   // exactly the path the failure names
	contains []string // substrings the printed failure must carry, the values among them
}

// TestMutationsAreRejected is the finding this package was written for. The four cases the reviewer
// found all passed the greps that used to be the whole of this gate: an unanchored substring search
// for 65532 is satisfied by 655320, one for 60 by 600, one for /healthz and /readyz by a Deployment
// whose probes point at each other's path, and counting cpu: lines is satisfied by a CPU limit with
// no CPU request. The rest are the same two mistakes in other fields: a correct value in the wrong
// place, or a superstring of the right one.
func TestMutationsAreRejected(t *testing.T) {
	const (
		pod = "spec.template.spec"
		ctr = pod + ".containers[name=dropshelf]"
	)

	cases := []struct {
		name  string
		edits []edit
		want  []expectation
	}{
		{
			// The reviewer's first case.
			name:  "a UID that is a superstring of the right one",
			edits: []edit{{from: "runAsUser: 65532\n", to: "runAsUser: 655320\n"}},
			want: []expectation{{
				path:     pod + ".securityContext.runAsUser",
				contains: []string{"want 65532", "got 655320"},
			}},
		},
		{
			// The reviewer's second case.
			name:  "a grace period that is a superstring of the right one",
			edits: []edit{{from: "terminationGracePeriodSeconds: 60\n", to: "terminationGracePeriodSeconds: 600\n"}},
			want: []expectation{{
				path:     pod + ".terminationGracePeriodSeconds",
				contains: []string{"want 60", "got 600"},
			}},
		},
		{
			// The reviewer's third case: both paths are still present, each on the wrong probe.
			name: "the two probe paths exchanged",
			edits: []edit{
				{
					from: "livenessProbe:\n          httpGet:\n            path: /healthz\n",
					to:   "livenessProbe:\n          httpGet:\n            path: /readyz\n",
				},
				{
					from: "          httpGet:\n            path: /readyz\n            port: http\n          periodSeconds: 5\n",
					to:   "          httpGet:\n            path: /healthz\n            port: http\n          periodSeconds: 5\n",
				},
			},
			want: []expectation{
				{
					path:     ctr + ".livenessProbe.httpGet.path",
					contains: []string{`want "/healthz"`, `got "/readyz"`},
				},
				{
					path:     ctr + ".readinessProbe.httpGet.path",
					contains: []string{`want "/readyz"`, `got "/healthz"`},
				},
			},
		},
		{
			// The reviewer's fourth case: one cpu: line still, on the wrong side of resources.
			name: "a CPU limit with no CPU request",
			edits: []edit{{
				from: "          limits:\n            memory: 512Mi\n          requests:\n            cpu: 250m\n            memory: 256Mi\n",
				to:   "          limits:\n            cpu: 250m\n            memory: 512Mi\n          requests:\n            memory: 256Mi\n",
			}},
			want: []expectation{
				{
					path:     ctr + ".resources.requests.cpu",
					contains: []string{`want "250m"`, "got nothing", ctr + ".resources.requests"},
				},
				{
					path:     ctr + ".resources.limits.cpu",
					contains: []string{"must be absent", `"250m"`},
				},
			},
		},
		{
			name: "the memory request and limit exchanged",
			edits: []edit{{
				from: "          limits:\n            memory: 512Mi\n          requests:\n            cpu: 250m\n            memory: 256Mi\n",
				to:   "          limits:\n            memory: 256Mi\n          requests:\n            cpu: 250m\n            memory: 512Mi\n",
			}},
			want: []expectation{
				{
					path:     ctr + ".resources.requests.memory",
					contains: []string{`want "256Mi"`, `got "512Mi"`},
				},
				{
					path:     ctr + ".resources.limits.memory",
					contains: []string{`want "512Mi"`, `got "256Mi"`},
				},
			},
		},
		{
			// readOnlyRootFilesystem is a container field. Moved to the pod securityContext the
			// value is still in the render, still true, and enforcing nothing.
			name: "readOnlyRootFilesystem moved to the pod security context",
			edits: []edit{
				{from: "          readOnlyRootFilesystem: true\n", to: ""},
				{
					from: "      securityContext:\n        fsGroup: 65532\n",
					to:   "      securityContext:\n        fsGroup: 65532\n        readOnlyRootFilesystem: true\n",
				},
			},
			want: []expectation{{
				path:     ctr + ".securityContext.readOnlyRootFilesystem",
				contains: []string{"want true", "got nothing", ctr + ".securityContext"},
			}},
		},
		{
			// The spool becomes a volume that survives a restart, while a second volume keeps a
			// 2Gi emptyDir so the value is still somewhere in the render.
			name: "the spool made persistent and its emptyDir left on another volume",
			edits: []edit{{
				from: "      - emptyDir:\n          sizeLimit: 2Gi\n        name: spool\n",
				to:   "      - name: spool\n        persistentVolumeClaim:\n          claimName: dropshelf-spool\n      - emptyDir:\n          sizeLimit: 2Gi\n        name: scratch\n",
			}},
			want: []expectation{
				{
					path:     pod + ".volumes[name=spool].emptyDir.sizeLimit",
					contains: []string{`want "2Gi"`, "got nothing", pod + ".volumes[name=spool]"},
				},
				{
					path:     pod + ".volumes[name=spool].persistentVolumeClaim",
					contains: []string{"must be absent", "claimName"},
				},
			},
		},
		{
			// A correct path aimed at the wrong listener: /healthz is not served on 9090.
			name: "the liveness probe aimed at the metrics port",
			edits: []edit{{
				from: "livenessProbe:\n          httpGet:\n            path: /healthz\n            port: http\n",
				to:   "livenessProbe:\n          httpGet:\n            path: /healthz\n            port: metrics\n",
			}},
			want: []expectation{{
				path:     ctr + ".livenessProbe.httpGet.port",
				contains: []string{`want "http"`, `got "metrics"`},
			}},
		},
		{
			// The metrics port annotation naming the API listener, which serves no metrics.
			name:  "the scrape port annotation moved to the API listener",
			edits: []edit{{from: `prometheus.io/port: "9090"`, to: `prometheus.io/port: "8080"`}},
			want: []expectation{{
				path:     `spec.template.metadata.annotations["prometheus.io/port"]`,
				contains: []string{`want "9090"`, `got "8080"`},
			}},
		},
		{
			// An Ingress route by port number, which can reach 9090 from outside the cluster.
			name: "the Ingress routing to a numbered port",
			edits: []edit{{
				from: "            port:\n              name: http\n        path: /\n        pathType: Prefix\n  - host: '*.drop.example.com'",
				to:   "            port:\n              number: 9090\n        path: /\n        pathType: Prefix\n  - host: '*.drop.example.com'",
			}},
			want: []expectation{
				{
					path:     "spec.rules[0].http.paths[0].backend.service.port.name",
					contains: []string{`want "http"`, "got nothing"},
				},
				{
					path:     "spec.rules[0].http.paths[0].backend.service.port.number",
					contains: []string{"must be absent", "9090"},
				},
			},
		},
	}

	for _, tc := range cases {
		for _, fixture := range fixtures {
			t.Run(tc.name+"/"+fixture, func(t *testing.T) {
				rendered := readFixture(t, fixture)
				for _, e := range tc.edits {
					if n := strings.Count(rendered, e.from); n != 1 {
						t.Fatalf("the text this case edits appears %d times, not once, so the case tests nothing; "+
							"the fixture has drifted from the mutation:\n%s", n, e.from)
					}
					rendered = strings.Replace(rendered, e.from, e.to, 1)
				}

				result, err := Check([]byte(rendered))
				if err != nil {
					t.Fatalf("Check: %v", err)
				}
				if result.OK() {
					t.Fatalf("the mutated render was accepted, and %d assertions held", result.Passed)
				}

				byPath := map[string]Failure{}
				for _, f := range result.Failures {
					byPath[f.Path] = f
				}
				for _, want := range tc.want {
					f, ok := byPath[want.path]
					if !ok {
						t.Errorf("no failure at %s; the failures were:\n%s", want.path, joinFailures(result.Failures))
						continue
					}
					msg := f.String()
					for _, sub := range want.contains {
						if !strings.Contains(msg, sub) {
							t.Errorf("the failure at %s does not name %q:\n%s", want.path, sub, msg)
						}
					}
					delete(byPath, want.path)
				}
				// Nothing else may fail: a mutation of one value must not be reported as several
				// unrelated ones, or the message stops telling an operator what to fix.
				for path, f := range byPath {
					t.Errorf("unexpected failure at %s:\n%s", path, f)
				}
			})
		}
	}
}

func TestARenderWithoutTheDeploymentFails(t *testing.T) {
	result, err := Check([]byte("apiVersion: v1\nkind: Namespace\nmetadata:\n  name: dropshelf\n"))
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if result.OK() {
		t.Fatal("a render carrying nothing but a Namespace was accepted")
	}
	msg := joinFailures(result.Failures)
	for _, want := range []string{"Deployment/dropshelf", "Ingress/dropshelf"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the failures do not mention %s:\n%s", want, msg)
		}
	}
}

func TestNonYAMLIsAnError(t *testing.T) {
	if _, err := Check([]byte("\tthis is not YAML: [")); err == nil {
		t.Fatal("unparseable input was accepted as a render")
	}
}

func joinFailures(failures []Failure) string {
	lines := make([]string, len(failures))
	for i, f := range failures {
		lines[i] = "  " + f.String()
	}
	return strings.Join(lines, "\n")
}
