package connector

import (
	"strings"
	"testing"

	"github.com/dropshelf/dropshelf/internal/store"
)

func TestSQLKindRegistered(t *testing.T) {
	k, ok := LookupKind("sql")
	if !ok {
		t.Fatal("the sql kind is not registered")
	}
	if k.Name() != "sql" {
		t.Fatalf("Name() = %q, want sql", k.Name())
	}
}

func TestKindOfUnknown(t *testing.T) {
	_, err := KindOf(&store.ConnectorSource{Name: "warehouse", Kind: "nope"})
	if err == nil {
		t.Fatal("KindOf accepted a kind nothing registered")
	}
	if !strings.Contains(err.Error(), "warehouse") || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("error %q does not name the source and its kind", err)
	}
}

func TestRegisterKindTwicePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("registering the sql kind a second time did not panic")
		}
	}()
	RegisterKind(sqlKind{})
}

func TestKindForDriver(t *testing.T) {
	// Registered once: the registry is the process's, and -count=2 runs this again.
	if _, ok := LookupDriver("kindtest"); !ok {
		Register(kindTestDriver{&fakeDriver{}})
	}
	k, ok := KindForDriver("kindtest")
	if !ok || k.Name() != "sql" {
		t.Fatalf("KindForDriver(kindtest) = %v, %v; want the sql kind", k, ok)
	}
	if _, ok := KindForDriver("no-such-driver"); ok {
		t.Fatal("KindForDriver found a kind for a driver nothing registered")
	}
}

// kindTestDriver is the fake driver under a name of its own, so registering it cannot collide.
type kindTestDriver struct{ *fakeDriver }

func (kindTestDriver) Name() string { return "kindtest" }
