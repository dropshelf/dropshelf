// Package k8scheck asserts, in the rendered output of the Kubernetes overlays, the values spec 13.2
// fixes: the two probe paths, the grace period, the pod and container security contexts, the
// resource requests and limits, the metrics annotations and the spool volume.
//
// It asserts typed values at YAML paths rather than searching the rendered text, because a
// substring search over a whole document accepts the two mistakes a real edit makes. A search for
// 65532 is satisfied by runAsUser: 655320, and a search for /healthz and /readyz is satisfied by a
// Deployment whose two probes point at each other's path; both of those passed the greps this
// package replaced. A path names the container, the volume and the probe it means, so a correct
// value in the wrong field fails, and a typed comparison makes 600 a different value from 60.
//
// Nothing here knows how to render: Check takes bytes, so its own correctness is checked by
// hermetic tests over committed renders and deliberate mutations of them (k8scheck_test.go).
package k8scheck

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Failure is one value that is wrong, missing, or present when it must not be.
type Failure struct {
	Resource string // "Deployment/dropshelf", the document the path is relative to.
	Path     string // The YAML path within that document.
	Want     string // The rendered form of the expected value; empty when MustBeAbsent.
	Got      string // The rendered form of what was there instead.
	Why      string // Why the value matters, printed under the failure. May be empty.

	// MustBeAbsent inverts the assertion: the path must name nothing, and Got is what it named.
	MustBeAbsent bool
}

func (f Failure) String() string {
	var b strings.Builder
	if f.MustBeAbsent {
		fmt.Fprintf(&b, "%s: %s: must be absent, and the render has %s", f.Resource, f.Path, f.Got)
	} else {
		fmt.Fprintf(&b, "%s: %s: want %s, got %s", f.Resource, f.Path, f.Want, f.Got)
	}
	if f.Why != "" {
		fmt.Fprintf(&b, "\n    %s", f.Why)
	}
	return b.String()
}

// Result is the verdict on one rendered manifest set.
type Result struct {
	Passed   int // Assertions that held, so a vacuous run is visible in the output.
	Failures []Failure
}

// OK reports whether every assertion held.
func (r Result) OK() bool { return len(r.Failures) == 0 }

// Options selects which render shape is being checked. The assertions on the Deployment and the
// Ingress are the same for every shape; what differs is what a render is allowed to leave out.
type Options struct {
	// NamespaceObject requires a Namespace/dropshelf document. True for a Kustomize render, whose
	// first apply on a fresh cluster fails without one; false for a Helm render, where the release
	// namespace is the operator's and a chart that shipped one would fight helm over it.
	NamespaceObject bool
}

// Check parses a rendered manifest set, the multi-document YAML that "kubectl kustomize" writes,
// and returns every spec 13.2 value that is wrong or missing. The error is non-nil only when the
// input is not YAML at all; wrong values are Failures, not errors. It is CheckWith for a Kustomize
// render.
func Check(rendered []byte) (Result, error) {
	return CheckWith(rendered, Options{NamespaceObject: true})
}

// CheckWith is Check with the render shape named.
func CheckWith(rendered []byte, opts Options) (Result, error) {
	docs, err := parse(rendered)
	if err != nil {
		return Result{}, err
	}
	if len(docs) == 0 {
		return Result{}, errors.New("the render contains no documents")
	}
	c := &checker{docs: docs, opts: opts}
	c.run()
	return c.result, nil
}

// document is one rendered resource, identified the way a failure names it.
type document struct {
	kind string
	name string
	root map[string]any
}

func (d document) resource() string { return d.kind + "/" + d.name }

func parse(rendered []byte) ([]document, error) {
	dec := yaml.NewDecoder(bytes.NewReader(rendered))
	var docs []document
	for i := 0; ; i++ {
		var root map[string]any
		err := dec.Decode(&root)
		if errors.Is(err, io.EOF) {
			return docs, nil
		}
		if err != nil {
			return nil, fmt.Errorf("document %d is not YAML: %w", i+1, err)
		}
		if root == nil { // An empty document, which kubectl does not write but a pipe can carry.
			continue
		}
		kind, _ := root["kind"].(string)
		name := ""
		if meta, ok := root["metadata"].(map[string]any); ok {
			name, _ = meta["name"].(string)
		}
		docs = append(docs, document{kind: kind, name: name, root: root})
	}
}

type checker struct {
	docs   []document
	opts   Options
	result Result
}

// The spool is a scratch directory the server empties at every startup, and the read-only root
// filesystem makes it and the object cache the only writable paths in the postgres overlay.
const spoolDir = "/tmp/dropshelf"

// The object cache's directory, a disposable emptyDir of its own: emptied at every startup, and
// sized against cache.maxBytes in the overlays.
const cacheDir = "/var/cache/dropshelf"

func (c *checker) run() {
	dep, ok := c.doc("Deployment", "dropshelf")
	if ok {
		c.deployment(dep)
	} else {
		c.result.Failures = append(c.result.Failures, Failure{
			Resource: "Deployment/dropshelf",
			Path:     "kind, metadata.name",
			Want:     "one document",
			Got:      "nothing",
			Why:      "every spec 13.2 value lives in this Deployment, so a render without it is unchecked",
		})
	}

	if ing, ok := c.doc("Ingress", "dropshelf"); ok {
		c.ingress(ing)
	} else {
		c.result.Failures = append(c.result.Failures, Failure{
			Resource: "Ingress/dropshelf",
			Path:     "kind, metadata.name",
			Want:     "one document",
			Got:      "nothing",
		})
	}

	// The Namespace every other object is placed in has to be part of a Kustomize render, or the
	// first apply of a fresh cluster fails on objects whose namespace does not exist yet. A Helm
	// render is exempt: see Options.NamespaceObject.
	if c.opts.NamespaceObject {
		if _, ok := c.doc("Namespace", "dropshelf"); !ok {
			c.result.Failures = append(c.result.Failures, Failure{
				Resource: "Namespace/dropshelf",
				Path:     "kind, metadata.name",
				Want:     "one document",
				Got:      "nothing",
			})
		} else {
			c.result.Passed++
		}
	}

	// Every namespaced object has to carry the namespace, the ones an overlay adds included. A
	// kustomization's namespace applies to the resources that kustomization declares, and an
	// overlay includes the base's rendered output rather than its resource list, so an overlay that
	// forgets its own namespace renders a PersistentVolumeClaim or a PodDisruptionBudget with none.
	// Those land wherever kubectl's current context points, while the Deployment lands in dropshelf.
	//
	// A cluster-scoped kind is exempt, because it has no namespace to carry and kustomize writes it
	// none. Nothing in either overlay is cluster-scoped today, so this exemption changes no verdict
	// now; it is here so that adding a ClusterIssuer, which is how cert-manager is configured on a
	// cluster that does not already have one, fails this gate for a real reason or not at all rather
	// than for a field the kind does not have.
	for _, d := range c.docs {
		if clusterScoped[d.kind] {
			continue
		}
		c.equal(d, "metadata.namespace", "dropshelf",
			"an object with no namespace lands wherever kubectl's current context points")
	}
}

// clusterScoped names the kinds that have no namespace: the ones these manifests already carry or
// could plausibly grow, and not an attempt at every kind a cluster can hold. A namespaced kind
// missing from this map is asserted as before, which is the safe direction; a cluster-scoped kind
// missing from it fails the gate for a field it cannot have, which is finding 13's trap and the
// reason the map exists.
var clusterScoped = map[string]bool{
	"Namespace":                      true,
	"ClusterRole":                    true,
	"ClusterRoleBinding":             true,
	"ClusterIssuer":                  true, // cert-manager, the peer of the namespaced Issuer
	"CustomResourceDefinition":       true,
	"IngressClass":                   true,
	"StorageClass":                   true,
	"PriorityClass":                  true,
	"PersistentVolume":               true,
	"ValidatingWebhookConfiguration": true,
	"MutatingWebhookConfiguration":   true,
}

func (c *checker) deployment(d document) {
	const (
		pod = "spec.template.spec"
		ctr = pod + `.containers[name=dropshelf]`
	)

	c.imageIsPinned(d, ctr+".image")

	c.equal(d, pod+".serviceAccountName", "dropshelf", "")
	c.equal(d, pod+".terminationGracePeriodSeconds", 60,
		"this has to cover timeouts.shutdown (50s), the budget an in-flight deploy gets after SIGTERM")

	c.equal(d, pod+".securityContext.runAsNonRoot", true, "")
	c.equal(d, pod+".securityContext.runAsUser", 65532,
		"the UID the distroless image's files are owned by, and the one Task 10 measured the server running as")
	c.equal(d, pod+".securityContext.runAsGroup", 65532, "")
	c.equal(d, pod+".securityContext.fsGroup", 65532,
		"what makes a mounted volume writable by that UID, which the sqlite overlay's PersistentVolumeClaim at /data needs")
	c.equal(d, pod+".securityContext.seccompProfile.type", "RuntimeDefault", "")

	// httpGet is the only probe kind this image can answer: it has no shell, no curl and no health
	// subcommand. Each probe is asserted at its own path, so exchanging the two paths fails, and the
	// port is asserted by name, so a probe aimed at the metrics listener fails.
	c.equal(d, ctr+".livenessProbe.httpGet.path", "/healthz",
		"/healthz is the liveness path; /readyz sheds traffic during shutdown and would restart the pod instead")
	c.equal(d, ctr+".livenessProbe.httpGet.port", "http", "")
	c.equal(d, ctr+".readinessProbe.httpGet.path", "/readyz",
		"/readyz is the readiness path; /healthz answers before the dependencies are up")
	c.equal(d, ctr+".readinessProbe.httpGet.port", "http", "")
	c.equal(d, ctr+`.ports[name=http].containerPort`, 8080, "")
	c.equal(d, ctr+`.ports[name=metrics].containerPort`, 9090, "")

	c.equal(d, ctr+".securityContext.allowPrivilegeEscalation", false, "")
	c.equal(d, ctr+".securityContext.readOnlyRootFilesystem", true,
		"a pod-level securityContext has no such field, so this value only takes effect on the container")
	c.equal(d, ctr+".securityContext.capabilities.drop", []any{"ALL"}, "")

	c.equal(d, ctr+".resources.requests.cpu", "250m", "")
	c.equal(d, ctr+".resources.requests.memory", "256Mi", "")
	c.equal(d, ctr+".resources.limits.memory", "512Mi",
		"the memory limit the operator's own reporting reads back")
	c.absent(d, ctr+".resources.limits.cpu",
		"spec 13.2 sets no CPU limit, because throttling the deploy workers and the zip inflation buys nothing here")

	c.equal(d, ctr+`.volumeMounts[name=spool].mountPath`, spoolDir, "server.spoolDir")
	c.equal(d, ctr+`.volumeMounts[name=config].mountPath`, "/etc/dropshelf", "")
	c.equal(d, pod+`.volumes[name=spool].emptyDir.sizeLimit`, "2Gi",
		"2Gi covers four concurrent 100MB uploads plus the files they inflate to")
	c.absent(d, pod+`.volumes[name=spool].persistentVolumeClaim`,
		"the server empties the spool at every startup, so it must not be a volume that survives a restart")
	c.equal(d, ctr+`.volumeMounts[name=cache].mountPath`, cacheDir, "cache.dir, the object cache's directory")
	c.equal(d, pod+`.volumes[name=cache].emptyDir.sizeLimit`, "10Gi",
		"cache.maxBytes in the overlays is 8GB, the margin for files a request still holds open after eviction and for fills in flight; the kubelet evicts a pod whose emptyDir exceeds this, so the two move together")
	c.absent(d, pod+`.volumes[name=cache].emptyDir.medium`,
		"medium: Memory is a tmpfs, which puts the object cache back in RAM")
	c.absent(d, pod+`.volumes[name=cache].persistentVolumeClaim`,
		"the cache is emptied at every startup and must not be a volume that survives a restart")
	c.equal(d, ctr+".resources.requests.ephemeral-storage", "12Gi",
		"the cache emptyDir's 10Gi plus the spool's 2Gi, both of which count against the pod's ephemeral storage, so the scheduler places the pod on a node with room for both")

	// Metrics discovery. /metrics is served on its own listener, so the port here is the metrics one
	// and never the API listener on 8080.
	c.equal(d, `spec.template.metadata.annotations["prometheus.io/scrape"]`, "true", "")
	c.equal(d, `spec.template.metadata.annotations["prometheus.io/port"]`, "9090",
		"the metrics listener; 8080 serves the API and no metrics")
	c.equal(d, `spec.template.metadata.annotations["prometheus.io/path"]`, "/metrics", "")
}

// floatingTags are the tags a later release can be republished under, so an image naming one is not
// the same image tomorrow. latest and an absent tag are the two Kubernetes itself treats as moving,
// by defaulting imagePullPolicy to Always; the rest are conventions that would reintroduce the same
// rollout without changing that default, which is why they are refused here rather than trusted to
// the pull policy.
var floatingTags = map[string]bool{
	"latest":  true,
	"dev":     true,
	"edge":    true,
	"stable":  true,
	"main":    true,
	"master":  true,
	"nightly": true,
}

const whyPinned = "a moving tag makes Kubernetes pull on every reschedule, so a node event can put a " +
	"binary two releases ahead onto a replica set running the old one, which is the rollout the N-1 " +
	"rule in docs/deployment.md section 8 forbids"

// imageIsPinned asserts that the container runs a named version rather than whatever a moving tag
// points at now. It is the one assertion in this package that spec 13.2 does not fix a value for,
// and it is here because nothing else in the repository can catch it: the kustomization's newTag is
// a line anyone can change, and the consequence is not a wrong value in a manifest but a mixed-version
// replica set arrived at by a node reschedule. A digest is pinned by definition and passes.
func (c *checker) imageIsPinned(d document, path string) {
	got, stoppedAt, found := lookup(d.root, path)
	image, isString := got.(string)
	switch {
	case !found:
		c.result.Failures = append(c.result.Failures, Failure{
			Resource: d.resource(),
			Path:     path,
			Want:     "an image reference with a pinned tag",
			Got:      fmt.Sprintf("nothing (the render stops at %s)", stoppedAt),
			Why:      "a container with no image is not a Deployment this gate can say anything about",
		})
	case !isString:
		c.result.Failures = append(c.result.Failures, Failure{
			Resource: d.resource(),
			Path:     path,
			Want:     "an image reference with a pinned tag",
			Got:      format(got),
		})
	default:
		tag, digest := imageTag(image)
		switch {
		case digest:
			c.result.Passed++
		case tag == "":
			c.result.Failures = append(c.result.Failures, Failure{
				Resource: d.resource(),
				Path:     path,
				Want:     "a pinned version tag",
				Got:      format(image) + ", which names no tag at all",
				Why:      whyPinned,
			})
		case floatingTags[tag]:
			c.result.Failures = append(c.result.Failures, Failure{
				Resource: d.resource(),
				Path:     path,
				Want:     "a pinned version tag",
				Got:      format(image),
				Why:      whyPinned,
			})
		default:
			c.result.Passed++
		}
	}
}

// imageTag returns the tag an image reference names, and reports separately when it is pinned by
// digest instead. Only the part after the last slash is examined, so a registry's own port, as in
// localhost:5000/dropshelf, is not read as a tag.
func imageTag(image string) (tag string, digest bool) {
	last := image[strings.LastIndexByte(image, '/')+1:]
	if strings.ContainsRune(last, '@') {
		return "", true
	}
	if i := strings.IndexByte(last, ':'); i >= 0 {
		return last[i+1:], false
	}
	return "", false
}

// ingress asserts that every route names the http port. Nothing from outside the cluster may reach
// the metrics listener, and a named port cannot be the wrong number by accident.
func (c *checker) ingress(d document) {
	rules, _, ok := lookup(d.root, "spec.rules")
	list, isList := rules.([]any)
	if !ok || !isList || len(list) == 0 {
		c.result.Failures = append(c.result.Failures, Failure{
			Resource: d.resource(),
			Path:     "spec.rules",
			Want:     "at least one rule",
			Got:      "nothing",
		})
		return
	}
	for i, rule := range list {
		paths, _, ok := lookup(rule, "http.paths")
		pathList, isList := paths.([]any)
		if !ok || !isList || len(pathList) == 0 {
			c.result.Failures = append(c.result.Failures, Failure{
				Resource: d.resource(),
				Path:     fmt.Sprintf("spec.rules[%d].http.paths", i),
				Want:     "at least one path",
				Got:      "nothing",
			})
			continue
		}
		for j := range pathList {
			base := fmt.Sprintf("spec.rules[%d].http.paths[%d].backend.service.port", i, j)
			c.equal(d, base+".name", "http", "")
			c.absent(d, base+".number",
				"a numbered port could route to the metrics listener on 9090; name the http port instead")
		}
	}
}

func (c *checker) doc(kind, name string) (document, bool) {
	for _, d := range c.docs {
		if d.kind == kind && d.name == name {
			return d, true
		}
	}
	return document{}, false
}

// equal asserts that path names exactly want, of the same YAML type.
func (c *checker) equal(d document, path string, want any, why string) {
	got, stoppedAt, found := lookup(d.root, path)
	switch {
	case !found:
		c.result.Failures = append(c.result.Failures, Failure{
			Resource: d.resource(),
			Path:     path,
			Want:     format(want),
			Got:      fmt.Sprintf("nothing (the render stops at %s)", stoppedAt),
			Why:      why,
		})
	case !reflect.DeepEqual(got, want):
		c.result.Failures = append(c.result.Failures, Failure{
			Resource: d.resource(),
			Path:     path,
			Want:     format(want),
			Got:      format(got),
			Why:      why,
		})
	default:
		c.result.Passed++
	}
}

// absent asserts that path names nothing.
func (c *checker) absent(d document, path string, why string) {
	got, _, found := lookup(d.root, path)
	if found {
		c.result.Failures = append(c.result.Failures, Failure{
			Resource:     d.resource(),
			Path:         path,
			Got:          format(got),
			Why:          why,
			MustBeAbsent: true,
		})
		return
	}
	c.result.Passed++
}

// lookup walks a decoded YAML value along path and returns the value path names.
//
// A path is a dotted sequence of steps, where a step is a mapping key, ["a key"] for a key that
// contains a dot or a slash, [7] for a sequence index, or [name=x] to select the element of a
// sequence whose name field is x. That last one is what nails a value to the container, volume or
// mount it belongs to, whatever order the renderer emitted them in.
//
// When the walk leads nowhere, the second return value is the longest prefix that did resolve, so a
// failure can say where the render stops rather than only that something is missing.
func lookup(root any, path string) (val any, stoppedAt string, found bool) {
	cur := root
	resolved := ""
	for _, s := range parsePath(path) {
		next, ok := s.apply(cur)
		if !ok {
			if resolved == "" {
				resolved = "the document root"
			}
			return nil, resolved, false
		}
		cur = next
		resolved = s.appendTo(resolved)
	}
	return cur, path, true
}

type stepKind int

const (
	keyStep stepKind = iota
	indexStep
	nameStep
)

type step struct {
	kind  stepKind
	key   string // keyStep
	index int    // indexStep
	name  string // nameStep
}

// parsePath panics on a malformed path. Every path in this package is a literal, so a malformed one
// is a bug in the checker, and the tests walk all of them.
func parsePath(path string) []step {
	var steps []step
	for i := 0; i < len(path); {
		switch path[i] {
		case '.':
			i++
		case '[':
			end := strings.IndexByte(path[i:], ']')
			if end < 0 {
				panic(fmt.Sprintf("k8scheck: unterminated [ in path %q", path))
			}
			inner := path[i+1 : i+end]
			i += end + 1
			switch {
			case strings.HasPrefix(inner, `"`) && strings.HasSuffix(inner, `"`) && len(inner) >= 2:
				steps = append(steps, step{kind: keyStep, key: inner[1 : len(inner)-1]})
			case strings.HasPrefix(inner, "name="):
				steps = append(steps, step{kind: nameStep, name: strings.TrimPrefix(inner, "name=")})
			default:
				n, err := strconv.Atoi(inner)
				if err != nil {
					panic(fmt.Sprintf("k8scheck: unrecognised selector [%s] in path %q", inner, path))
				}
				steps = append(steps, step{kind: indexStep, index: n})
			}
		default:
			j := i
			for j < len(path) && path[j] != '.' && path[j] != '[' {
				j++
			}
			steps = append(steps, step{kind: keyStep, key: path[i:j]})
			i = j
		}
	}
	if len(steps) == 0 {
		panic(fmt.Sprintf("k8scheck: empty path %q", path))
	}
	return steps
}

func (s step) apply(v any) (any, bool) {
	switch s.kind {
	case keyStep:
		m, ok := v.(map[string]any)
		if !ok {
			return nil, false
		}
		got, ok := m[s.key]
		return got, ok
	case indexStep:
		l, ok := v.([]any)
		if !ok || s.index < 0 || s.index >= len(l) {
			return nil, false
		}
		return l[s.index], true
	case nameStep:
		l, ok := v.([]any)
		if !ok {
			return nil, false
		}
		for _, e := range l {
			m, ok := e.(map[string]any)
			if !ok {
				continue
			}
			if n, _ := m["name"].(string); n == s.name {
				return m, true
			}
		}
		return nil, false
	}
	return nil, false
}

// appendTo renders this step onto the path prefix that led to it.
func (s step) appendTo(prefix string) string {
	switch s.kind {
	case indexStep:
		return prefix + "[" + strconv.Itoa(s.index) + "]"
	case nameStep:
		return prefix + "[name=" + s.name + "]"
	default:
		if strings.ContainsAny(s.key, "./") {
			return prefix + `["` + s.key + `"]`
		}
		if prefix == "" {
			return s.key
		}
		return prefix + "." + s.key
	}
}

// format renders a decoded YAML value the way a failure message should show it: strings quoted, so
// the string "9090" is visibly not the number 9090, and a mapping shown by its keys, so a value
// replaced by a whole block is legible on one line.
func format(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case string:
		return strconv.Quote(t)
	case []any:
		parts := make([]string, len(t))
		for i, e := range t {
			parts[i] = format(e)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return "a mapping with keys " + strings.Join(keys, ", ")
	default:
		return fmt.Sprint(v)
	}
}
