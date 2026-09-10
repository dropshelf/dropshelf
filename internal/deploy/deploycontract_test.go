package deploy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

// contractPath is the table this test shares with the dashboard's own half,
// web/src/lib/deployContract.test.ts. It is committed rather than generated, so neither half can
// move the expectations by running.
const contractPath = "../../test/fixtures/folder-deploy-contract.json"

type contractCase struct {
	Name string `json:"name"`
	// Drop is what the browser was handed. It is null for an archive no folder drop can produce, a
	// zip a person built themselves, which only this half of the contract runs.
	Drop []string `json:"drop"`
	// Archive is what reaches this package: the entry names inside the uploaded zip.
	Archive []string `json:"archive"`
	// Published is the address each surviving file serves at, which is Inspect's Entry.Path.
	Published []string `json:"published"`
	// HasIndex is the dashboard's missing-root-index warning, asserted here against Published so the
	// two halves cannot disagree about what the reader was told.
	HasIndex bool `json:"hasIndex"`
}

func loadContract(t *testing.T) []contractCase {
	t.Helper()
	raw, err := os.ReadFile(filepath.FromSlash(contractPath))
	require.NoError(t, err)
	var doc struct {
		Cases []contractCase `json:"cases"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))
	require.NotEmpty(t, doc.Cases)
	return doc.Cases
}

// TestFolderDeployContract is the server half of the one test that carries a folder through both
// layers. The dashboard's half asserts that its collector turns each case's drop into that case's
// archive; this one asserts that the archive publishes at that case's addresses. Normalisation lives
// here and nowhere else, so a browser that started stripping a root again would make the two columns
// disagree and fail the other half, and a change to the rule below fails this one.
func TestFolderDeployContract(t *testing.T) {
	for _, c := range loadContract(t) {
		t.Run(c.Name, func(t *testing.T) {
			files := make([]zfile, 0, len(c.Archive))
			for _, name := range c.Archive {
				files = append(files, zfile{name: name, body: "x"})
			}
			insp, err := Inspect(buildZip(t, files...), lim)
			require.NoError(t, err)
			require.ElementsMatch(t, c.Published, paths(insp))
			// The contradiction this contract exists to prevent: a warning about a missing root index
			// that the published tree disagrees with.
			require.Equal(t, c.HasIndex, slices.Contains(c.Published, "index.html"),
				"the warning the dashboard shows and the published root have to agree")
		})
	}
}
