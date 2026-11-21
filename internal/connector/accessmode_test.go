package connector

import "testing"

func TestOwnModeRegisteredAndTheDefault(t *testing.T) {
	m, ok := LookupAccessMode(AccessOwn)
	if !ok {
		t.Fatal("the own access mode is not registered")
	}
	if m.Describe == "" {
		t.Fatal("the own mode says nothing of what it does")
	}
	if names := AccessModeNames(); len(names) == 0 || names[0] != AccessOwn {
		t.Fatalf("AccessModeNames() = %v, want own first", names)
	}
}

func TestRegisterAccessModeTwicePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("registering the own mode a second time did not panic")
		}
	}()
	RegisterAccessMode(AccessMode{Name: AccessOwn})
}

func TestLookupAccessModeUnknown(t *testing.T) {
	if _, ok := LookupAccessMode("nope"); ok {
		t.Fatal("found an access mode nothing registered")
	}
}
