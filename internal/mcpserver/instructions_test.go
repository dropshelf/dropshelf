package mcpserver

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/api"
)

// The bounds of design section 8: under 1,200 bytes in both forms, the platform sentence inside the
// first 512, and an off capability named as off rather than left out.
func TestInstructionsNameThePlatformAndFitTheHosts(t *testing.T) {
	on := Instructions(api.InstanceRepr{BaseDomain: "drop.example.com", Platform: api.PlatformRepr{DB: api.PlatformDBRepr{Enabled: true}, Assets: api.PlatformAssetsRepr{Enabled: true}}})
	off := Instructions(api.InstanceRepr{BaseDomain: "drop.example.com"})
	dbOnly := Instructions(api.InstanceRepr{BaseDomain: "drop.example.com", Platform: api.PlatformRepr{DB: api.PlatformDBRepr{Enabled: true}}})
	filesOnly := Instructions(api.InstanceRepr{BaseDomain: "drop.example.com", Platform: api.PlatformRepr{Assets: api.PlatformAssetsRepr{Enabled: true}}})
	for _, s := range []string{on, off, dbOnly, filesOnly} {
		require.Less(t, len(s), maxInstructions)
		require.Contains(t, s, "<name>.drop.example.com")
		require.Contains(t, s, "get_platform_guide")
		require.Contains(t, s, "add_person", "agents learn that a drop is shared with viewers and editors")
		require.Contains(t, s, "dropshelf://docs/agents")
		require.Contains(t, s, "open change requests", "agents learn to read and answer change requests before changing a drop")
		require.Contains(t, s, "reply to and resolve", "the habit has both halves: say what changed, then resolve")
		require.Contains(t, s, "add_comment", "an agent that reviews a drop leaves its findings with a tool")
		require.Contains(t, s, "fetch_from_drop", "and checks its work without a browser")
		i := strings.Index(s, "/_dropshelf/")
		require.Greater(t, i, 0)
		require.Less(t, i, 512, "the platform sentence starts inside the first 512 bytes")
	}
	require.Contains(t, on, "identity (the signed-in visitor), the drop database with realtime sync, and uploaded assets.")
	require.NotContains(t, on, "not enabled")
	require.Contains(t, off, "identity (the signed-in visitor). The drop database and uploaded assets are not enabled on this instance.")
	require.NotContains(t, off, "realtime")
	require.Contains(t, on, "share_collection")
	require.NotContains(t, off, "share_collection", "a tool the instance does not serve is not named")
	require.Contains(t, dbOnly, "identity (the signed-in visitor) and the drop database with realtime sync. Uploaded assets are not enabled on this instance.")
	require.Contains(t, filesOnly, "identity (the signed-in visitor) and uploaded assets. The drop database is not enabled on this instance.")
}

// The SDK returns ServerOptions.Instructions from server/discover and from initialize; the client
// keeps whichever it got, so one assertion covers both protocol generations.
func TestTheServerSendsItsInstructions(t *testing.T) {
	h := newHarness(t)
	s := h.session(t, "alice")
	require.Contains(t, s.InitializeResult().Instructions, "call get_platform_guide")
	require.Contains(t, s.InitializeResult().Instructions, "not enabled on this instance", "the harness instance has the database off")
}

// Every combination of the three switches fits, with a base domain longer than the example's: the
// bound is the hosts', and the longest text is not the one with everything on, since a capability
// that is off is named as off.
func TestInstructionsFitInEveryConfiguration(t *testing.T) {
	for i := 0; i < 8; i++ {
		inst := api.InstanceRepr{BaseDomain: "drops.internal.example-company.com"}
		inst.Platform.DB.Enabled = i&1 != 0
		inst.Platform.Assets.Enabled = i&2 != 0
		inst.Platform.Connectors.Enabled = i&4 != 0
		got := Instructions(inst)
		require.Less(t, len(got), maxInstructions, "db %v, assets %v, connectors %v: %d bytes", inst.Platform.DB.Enabled, inst.Platform.Assets.Enabled, inst.Platform.Connectors.Enabled, len(got))
	}
}
