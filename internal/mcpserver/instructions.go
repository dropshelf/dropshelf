package mcpserver

import (
	"fmt"

	"github.com/dropshelf/dropshelf/internal/api"
)

// maxInstructions is the bound design section 8 sets, raised from 1,200 for the connectors
// sentence. Hosts cut the field early, Claude Code at 2 KB and ChatGPT reading only the first 512
// bytes, so the text stays well under both and the platform sentence sits inside the first 512.
const maxInstructions = 1400

// connectorsSentence is the connectors flow (design 2026-10-26 section 14.3), said only where
// connectors are on, since an agent told of tools it is not served would look for them.
const connectorsSentence = " Company data: list_sources and describe_source show what you may read, run_query tries SQL; put a drop's queries in _dropshelf/queries.yaml, read them with dropshelf.connect(); a query that waits for an admin is pending."

// platformSentence names what a drop's page can use, and names an off capability as off rather than
// leaving it out, so an agent does not guess it is there.
func platformSentence(db, assets bool) string {
	const identity = "identity (the signed-in visitor)"
	switch {
	case db && assets:
		return identity + ", the drop database with realtime sync, and uploaded assets."
	case db:
		return identity + " and the drop database with realtime sync. Uploaded assets are not enabled on this instance."
	case assets:
		return identity + " and uploaded assets. The drop database is not enabled on this instance."
	}
	return identity + ". The drop database and uploaded assets are not enabled on this instance."
}

// Instructions renders the server's instructions field from the instance representation, in the
// four-part shape hosts document for it: the domain, the capabilities, the cross-tool rule, the
// boundary. Tool-specific detail stays in the tool descriptions. A capability that is off is named
// as off rather than omitted, which is the database spec's rule for the instance field applied to
// the one surface every host reads. The inputs are configuration, so this runs once at startup.
func Instructions(inst api.InstanceRepr) string {
	platform := platformSentence(inst.Platform.DB.Enabled, inst.Platform.Assets.Enabled)
	connectors := ""
	if inst.Platform.Connectors.Enabled {
		connectors = connectorsSentence
	}
	return fmt.Sprintf("dropshelf hosts drops, static sites, for one organisation; drops live at <name>.%s and only signed-in members open them. Read get_type_guide before creating or changing a drop. write_drop_files makes a version from changed files on the base you name; other tools take a drop's slug. "+
		"Tools also publish, share, rename, set retention of and delete drops, each acting as the token's owner. "+
		"A site's page can use platform APIs on its own host under /_dropshelf/: %s "+
		"Before writing a site that uses them, call get_platform_guide and follow it; it has this instance's limits. "+
		"add_person adds a viewer or an editor, who may deploy too; only the owner or an admin sets who sees a drop. "+
		"A taken name's tool error lists free alternatives. "+
		"To deploy a site you built on disk, with a shell: call create_upload once it is finished (its ticket lasts ten minutes), run the curl command it returns, then publish_version. "+
		"The agents guide (dropshelf://docs/agents) has the HTTP API. "+
		"Before changing a drop, read its open change requests (list_comments); reply to and resolve those you fix.%s",
		inst.BaseDomain, platform, connectors)
}
