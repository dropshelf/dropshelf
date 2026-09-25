package k8scheck

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The fixtures are exactly what "kubectl kustomize" writes for the two overlays and what
// "helm template" writes for the chart's two shapes. Regenerate them after any change under
// deploy/k8s or charts/dropshelf:
//
//	kubectl kustomize deploy/k8s/overlays/postgres > internal/k8scheck/testdata/render-postgres.yaml
//	kubectl kustomize deploy/k8s/overlays/sqlite   > internal/k8scheck/testdata/render-sqlite.yaml
//	helm template dropshelf charts/dropshelf --namespace dropshelf -f charts/dropshelf/render-values/postgres.yaml > internal/k8scheck/testdata/render-chart-postgres.yaml
//	helm template dropshelf charts/dropshelf --namespace dropshelf -f charts/dropshelf/render-values/sqlite.yaml   > internal/k8scheck/testdata/render-chart-sqlite.yaml
//
// What each half of this file catches when a fixture goes stale, which is not the same thing.
// TestRendersCarryTheValues requires every assertion to hold on every fixture, so drift that moves
// an asserted value announces itself here; drift that moves anything else, a label or a field this
// package says nothing about, does not, and `make k8s-render` over the live overlays and chart is
// what covers that. Every mutation below asserts that the text it edits is present exactly once, so
// drift that moves the text a negative case edits fails rather than quietly testing nothing.
var fixtures = []string{"render-postgres.yaml", "render-sqlite.yaml"}

func readFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}
	return string(b)
}

// Every fixture is checked under every render shape it may be checked as. A Kustomize render
// carries its Namespace object, so it holds with the Namespace required and with it not required;
// the rows with it not required are what show that NamespaceObject false turns off that one
// assertion and not the rest of the checker. The chart's renders carry no Namespace object, so they
// are checked with that expectation off only.
func TestRendersCarryTheValues(t *testing.T) {
	cases := []struct {
		fixture string
		opts    Options
	}{
		{"render-postgres.yaml", Options{NamespaceObject: true}},
		{"render-sqlite.yaml", Options{NamespaceObject: true}},
		{"render-postgres.yaml", Options{NamespaceObject: false}},
		{"render-sqlite.yaml", Options{NamespaceObject: false}},
		{"render-chart-postgres.yaml", Options{NamespaceObject: false}},
		{"render-chart-sqlite.yaml", Options{NamespaceObject: false}},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%s/%+v", tc.fixture, tc.opts), func(t *testing.T) {
			result, err := CheckWith([]byte(readFixture(t, tc.fixture)), tc.opts)
			if err != nil {
				t.Fatalf("CheckWith: %v", err)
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
				from: "          limits:\n            memory: 512Mi\n          requests:\n            cpu: 250m\n            ephemeral-storage: 12Gi\n            memory: 256Mi\n",
				to:   "          limits:\n            cpu: 250m\n            memory: 512Mi\n          requests:\n            ephemeral-storage: 12Gi\n            memory: 256Mi\n",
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
				from: "          limits:\n            memory: 512Mi\n          requests:\n            cpu: 250m\n            ephemeral-storage: 12Gi\n            memory: 256Mi\n",
				to:   "          limits:\n            memory: 256Mi\n          requests:\n            cpu: 250m\n            ephemeral-storage: 12Gi\n            memory: 512Mi\n",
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
			// The cache volume given a memory medium: valid YAML, and the object cache is in RAM again.
			name: "the cache emptyDir made a tmpfs",
			edits: []edit{{
				from: "      - emptyDir:\n          sizeLimit: 10Gi\n        name: cache\n",
				to:   "      - emptyDir:\n          medium: Memory\n          sizeLimit: 10Gi\n        name: cache\n",
			}},
			want: []expectation{{
				path:     pod + ".volumes[name=cache].emptyDir.medium",
				contains: []string{"must be absent", `"Memory"`},
			}},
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
			// The tag the base carried until finding F3: valid YAML, a real image, and a container
			// that pulls something different after the next release.
			name:  "the image tag moved back to latest",
			edits: []edit{{from: "image: ghcr.io/dropshelf/dropshelf:v0.1.0\n", to: "image: ghcr.io/dropshelf/dropshelf:latest\n"}},
			want: []expectation{{
				path:     ctr + ".image",
				contains: []string{"want a pinned version tag", `got "ghcr.io/dropshelf/dropshelf:latest"`, "N-1 rule"},
			}},
		},
		{
			// No tag at all, which Kubernetes reads as latest and pulls on every reschedule for the
			// same reason. The registry's own name carries no colon, so nothing here mistakes a
			// missing tag for a present one.
			name:  "the image naming no tag",
			edits: []edit{{from: "image: ghcr.io/dropshelf/dropshelf:v0.1.0\n", to: "image: ghcr.io/dropshelf/dropshelf\n"}},
			want: []expectation{{
				path:     ctr + ".image",
				contains: []string{"want a pinned version tag", "which names no tag at all"},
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

// The two references that are pinned without naming a version tag. Neither is what these overlays
// carry, and both are what an operator running their own build would put there, so refusing either
// would push them back to :latest to get the gate green.
func TestPinnedImagesOtherThanAVersionTagAreAccepted(t *testing.T) {
	for _, image := range []string{
		"ghcr.io/dropshelf/dropshelf@sha256:" + strings.Repeat("ab", 32),
		"registry.internal:5000/dropshelf/dropshelf:2026.09.09",
	} {
		t.Run(image, func(t *testing.T) {
			rendered := strings.Replace(readFixture(t, fixtures[0]),
				"image: ghcr.io/dropshelf/dropshelf:v0.1.0", "image: "+image, 1)
			result, err := Check([]byte(rendered))
			if err != nil {
				t.Fatalf("Check: %v", err)
			}
			for _, f := range result.Failures {
				t.Errorf("unexpected failure: %s", f)
			}
		})
	}
}

// Finding 13: the namespace assertion used to run on every document that was not a Namespace, so a
// cluster-scoped kind failed the gate for a field its kind does not have. The two cases are one
// test, because what makes the exemption safe is that it did not turn the assertion off.
func TestTheNamespaceAssertionSkipsClusterScopedKindsOnly(t *testing.T) {
	base := readFixture(t, fixtures[0])

	clusterIssuer := base + "---\napiVersion: cert-manager.io/v1\nkind: ClusterIssuer\nmetadata:\n  name: letsencrypt\n"
	result, err := Check([]byte(clusterIssuer))
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	for _, f := range result.Failures {
		t.Errorf("a cluster-scoped kind was failed for having no namespace: %s", f)
	}

	// A namespaced kind an overlay forgot to place, which is the mistake the assertion exists for
	// and which the exemption must leave caught.
	pdb := base + "---\napiVersion: policy/v1\nkind: PodDisruptionBudget\nmetadata:\n  name: dropshelf-extra\n"
	result, err = Check([]byte(pdb))
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if result.OK() {
		t.Fatal("a namespaced document with no namespace was accepted")
	}
	msg := joinFailures(result.Failures)
	if !strings.Contains(msg, "PodDisruptionBudget/dropshelf-extra") || !strings.Contains(msg, "metadata.namespace") {
		t.Errorf("the failure does not name the unplaced object and its missing namespace:\n%s", msg)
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

// A Helm render carries no Namespace object: the release namespace is the operator's, created with
// --create-namespace or beforehand, and a chart that shipped one would fight helm over it. The
// checker has to be told, because for a Kustomize render the missing Namespace is the real failure
// that leaves the first apply of a fresh cluster with nowhere to put its objects. Whether the rest
// of the checker still runs with the Namespace not required is TestRendersCarryTheValues' question.
func TestARenderWithoutTheNamespaceObjectPassesOnlyWhenAllowed(t *testing.T) {
	stripped := removeDocument(t, readFixture(t, "render-postgres.yaml"), "kind: Namespace")

	got, err := Check([]byte(stripped))
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !hasFailureAt(got, "Namespace/dropshelf", "kind, metadata.name") {
		t.Errorf("Check accepted a render with no Namespace object; failures: %v", got.Failures)
	}
	// The missing Namespace is one mistake and must be reported as one, or the message stops
	// telling an operator what to fix.
	if len(got.Failures) != 1 {
		t.Errorf("want only the Namespace failure, got %d:\n%s", len(got.Failures), joinFailures(got.Failures))
	}

	got, err = CheckWith([]byte(stripped), Options{NamespaceObject: false})
	if err != nil {
		t.Fatalf("CheckWith: %v", err)
	}
	for _, f := range got.Failures {
		t.Errorf("unexpected failure with NamespaceObject false: %s", f)
	}
}

// removeDocument drops the one YAML document that contains marker, and fails if it is not present
// exactly once, so a fixture that drifts fails loudly rather than testing nothing.
func removeDocument(t *testing.T, rendered, marker string) string {
	t.Helper()
	docs := strings.Split(rendered, "\n---\n")
	kept := docs[:0]
	removed := 0
	for _, d := range docs {
		if strings.Contains(d, marker) {
			removed++
			continue
		}
		kept = append(kept, d)
	}
	if removed != 1 {
		t.Fatalf("marker %q found in %d documents, want exactly 1", marker, removed)
	}
	return strings.Join(kept, "\n---\n")
}

func hasFailureAt(r Result, resource, path string) bool {
	for _, f := range r.Failures {
		if f.Resource == resource && f.Path == path {
			return true
		}
	}
	return false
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
