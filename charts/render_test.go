//go:build chart

// Package charts holds the rendered-chart check make chart-lint runs: helm template with the chart's
// defaults, decoded into the few typed shapes below, and the values spec 13.2 fixes asserted on them.
// helm lint only says the chart renders; this says it renders the Deployment the runbook describes.
// It needs helm on PATH, which is why it sits behind the chart build tag rather than in make test.
package charts

import (
	"bytes"
	"errors"
	"io"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

type object struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Spec yaml.Node `yaml:"spec"`
}

type deployment struct {
	Template struct {
		Metadata struct {
			Annotations map[string]string `yaml:"annotations"`
		} `yaml:"metadata"`
		Spec struct {
			ServiceAccountName            string `yaml:"serviceAccountName"`
			TerminationGracePeriodSeconds int    `yaml:"terminationGracePeriodSeconds"`
			SecurityContext               struct {
				RunAsNonRoot   *bool `yaml:"runAsNonRoot"`
				RunAsUser      int   `yaml:"runAsUser"`
				RunAsGroup     int   `yaml:"runAsGroup"`
				FSGroup        int   `yaml:"fsGroup"`
				SeccompProfile struct {
					Type string `yaml:"type"`
				} `yaml:"seccompProfile"`
			} `yaml:"securityContext"`
			Containers []container `yaml:"containers"`
			Volumes    []struct {
				Name     string `yaml:"name"`
				EmptyDir *struct {
					SizeLimit string `yaml:"sizeLimit"`
					Medium    string `yaml:"medium"`
				} `yaml:"emptyDir"`
				PersistentVolumeClaim any `yaml:"persistentVolumeClaim"`
			} `yaml:"volumes"`
		} `yaml:"spec"`
	} `yaml:"template"`
}

type probe struct {
	HTTPGet struct {
		Path string `yaml:"path"`
		Port string `yaml:"port"`
	} `yaml:"httpGet"`
}

type container struct {
	Name  string `yaml:"name"`
	Image string `yaml:"image"`
	Ports []struct {
		Name          string `yaml:"name"`
		ContainerPort int    `yaml:"containerPort"`
	} `yaml:"ports"`
	LivenessProbe   probe `yaml:"livenessProbe"`
	ReadinessProbe  probe `yaml:"readinessProbe"`
	SecurityContext struct {
		AllowPrivilegeEscalation *bool `yaml:"allowPrivilegeEscalation"`
		ReadOnlyRootFilesystem   *bool `yaml:"readOnlyRootFilesystem"`
		Capabilities             struct {
			Drop []string `yaml:"drop"`
		} `yaml:"capabilities"`
	} `yaml:"securityContext"`
	Resources struct {
		Requests map[string]string `yaml:"requests"`
		Limits   map[string]string `yaml:"limits"`
	} `yaml:"resources"`
	VolumeMounts []struct {
		Name      string `yaml:"name"`
		MountPath string `yaml:"mountPath"`
	} `yaml:"volumeMounts"`
}

type ingress struct {
	Rules []struct {
		HTTP struct {
			Paths []struct {
				Backend struct {
					Service struct {
						Port map[string]any `yaml:"port"`
					} `yaml:"service"`
				} `yaml:"backend"`
			} `yaml:"paths"`
		} `yaml:"http"`
	} `yaml:"rules"`
}

func render(t *testing.T) []object {
	t.Helper()
	out, err := exec.Command("helm", "template", "dropshelf", "dropshelf", "--namespace", "dropshelf").Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		t.Fatalf("helm template: %v\n%s", err, exit.Stderr)
	}
	require.NoError(t, err, "helm has to be on PATH")
	dec := yaml.NewDecoder(bytes.NewReader(out))
	var objs []object
	for {
		var o object
		err := dec.Decode(&o)
		if errors.Is(err, io.EOF) {
			return objs
		}
		require.NoError(t, err)
		if o.Kind != "" {
			objs = append(objs, o)
		}
	}
}

func find(t *testing.T, objs []object, kind, name string, into any) object {
	t.Helper()
	for _, o := range objs {
		if o.Kind == kind && o.Metadata.Name == name {
			require.NoError(t, o.Spec.Decode(into))
			return o
		}
	}
	t.Fatalf("the render has no %s/%s", kind, name)
	return object{}
}

func TestTheChartRendersTheDeploymentTheRunbookDescribes(t *testing.T) {
	objs := render(t)
	for _, o := range objs {
		if o.Kind != "Pod" { // helm test hooks render into the release namespace too, but say so themselves
			require.Equal(t, "dropshelf", o.Metadata.Namespace, "%s/%s: an object with no namespace lands wherever kubectl points", o.Kind, o.Metadata.Name)
		}
	}

	var d deployment
	find(t, objs, "Deployment", "dropshelf", &d)
	pod := d.Template.Spec
	require.Equal(t, "dropshelf", pod.ServiceAccountName)
	require.Equal(t, 60, pod.TerminationGracePeriodSeconds, "covers timeouts.shutdown (50s), the budget an in-flight deploy gets after SIGTERM")
	require.NotNil(t, pod.SecurityContext.RunAsNonRoot)
	require.True(t, *pod.SecurityContext.RunAsNonRoot)
	require.Equal(t, 65532, pod.SecurityContext.RunAsUser, "the UID the distroless image's files are owned by")
	require.Equal(t, 65532, pod.SecurityContext.RunAsGroup)
	require.Equal(t, 65532, pod.SecurityContext.FSGroup)
	require.Equal(t, "RuntimeDefault", pod.SecurityContext.SeccompProfile.Type)

	var c *container
	for i := range pod.Containers {
		if pod.Containers[i].Name == "dropshelf" {
			c = &pod.Containers[i]
		}
	}
	require.NotNil(t, c, "the dropshelf container")
	last := c.Image[strings.LastIndexByte(c.Image, '/')+1:]
	if !strings.Contains(last, "@") { // a digest pins on its own
		_, tag, ok := strings.Cut(last, ":")
		require.True(t, ok, "%s names no tag", c.Image)
		require.NotContains(t, []string{"latest", "dev", "edge", "stable", "main", "master", "nightly"}, tag,
			"a moving tag lets a reschedule pull a different binary onto the replica set")
	}

	require.Equal(t, "/healthz", c.LivenessProbe.HTTPGet.Path, "/readyz sheds traffic during shutdown and would restart the pod instead")
	require.Equal(t, "http", c.LivenessProbe.HTTPGet.Port)
	require.Equal(t, "/readyz", c.ReadinessProbe.HTTPGet.Path, "/healthz answers before the dependencies are up")
	require.Equal(t, "http", c.ReadinessProbe.HTTPGet.Port)
	ports := map[string]int{}
	for _, p := range c.Ports {
		ports[p.Name] = p.ContainerPort
	}
	require.Equal(t, map[string]int{"http": 8080, "metrics": 9090}, ports)

	sc := c.SecurityContext
	require.NotNil(t, sc.AllowPrivilegeEscalation)
	require.False(t, *sc.AllowPrivilegeEscalation)
	require.NotNil(t, sc.ReadOnlyRootFilesystem)
	require.True(t, *sc.ReadOnlyRootFilesystem, "only a container can carry it")
	require.Equal(t, []string{"ALL"}, sc.Capabilities.Drop)

	require.Equal(t, "250m", c.Resources.Requests["cpu"])
	require.Equal(t, "256Mi", c.Resources.Requests["memory"])
	require.Equal(t, "12Gi", c.Resources.Requests["ephemeral-storage"], "the cache's 10Gi plus the spool's 2Gi")
	require.Equal(t, "512Mi", c.Resources.Limits["memory"])
	require.NotContains(t, c.Resources.Limits, "cpu", "no CPU limit: throttling the deploy workers buys nothing")

	seen := map[string]bool{}
	mounts := map[string]string{}
	for _, m := range c.VolumeMounts {
		mounts[m.Name] = m.MountPath
	}
	require.Equal(t, "/tmp/dropshelf", mounts["spool"], "server.spoolDir")
	require.Equal(t, "/var/cache/dropshelf", mounts["cache"], "cache.dir")
	require.Equal(t, "/etc/dropshelf", mounts["config"])
	for _, v := range pod.Volumes {
		switch v.Name {
		case "spool", "cache":
			seen[v.Name] = true
			require.Nil(t, v.PersistentVolumeClaim, "%s is emptied at every startup and must not survive a restart", v.Name)
			require.NotNil(t, v.EmptyDir, v.Name)
			require.Empty(t, v.EmptyDir.Medium, "%s: medium Memory would put it in RAM", v.Name)
			want := map[string]string{"spool": "2Gi", "cache": "10Gi"}[v.Name]
			require.Equal(t, want, v.EmptyDir.SizeLimit, v.Name)
		}
	}

	require.Equal(t, map[string]bool{"spool": true, "cache": true}, seen, "both emptyDirs are rendered")

	a := d.Template.Metadata.Annotations
	require.Equal(t, "true", a["prometheus.io/scrape"])
	require.Equal(t, "9090", a["prometheus.io/port"], "the metrics listener; 8080 serves no metrics")
	require.Equal(t, "/metrics", a["prometheus.io/path"])

	var ing ingress
	find(t, objs, "Ingress", "dropshelf", &ing)
	require.NotEmpty(t, ing.Rules)
	for _, r := range ing.Rules {
		require.NotEmpty(t, r.HTTP.Paths)
		for _, p := range r.HTTP.Paths {
			require.Equal(t, map[string]any{"name": "http"}, p.Backend.Service.Port, "a numbered port could route to the metrics listener")
		}
	}
}
