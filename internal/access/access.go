// Package access holds the two decisions every layer makes about a site: who may manage it and who
// may see it (design 2026-09-14 section 5). The API, the site host and the deploy service all call
// these rather than carrying a copy of the rule.
package access

import (
	"context"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/store"
)

// CanManage reports whether p may redeploy, publish, rename, change or delete the site: the owner
// and admins. It implies CanView.
//
// An empty UserID is nobody, so it matches no owner. The site host hands this function the zero
// principal for an anonymous visitor, and a Site literal built in a handler or restored from an
// older row can carry an empty OwnerID, so a bare equality would make those two empties an owner.
func CanManage(p auth.Principal, site *store.Site) bool {
	if p.Admin {
		return true
	}
	return p.UserID != "" && p.UserID == site.OwnerID
}

// CanView is the table of section 5.1. It reads the grants table only for a restricted site and a
// caller who is neither owner nor admin, the one case the row alone cannot settle. An empty
// visibility is public: it is what a Site built before the column existed carries.
//
// A denial is (false, nil), never an error: the caller turns it into the answer it gives for a site
// that does not exist, and an error means the decision could not be made at all.
func CanView(ctx context.Context, grants store.GrantRepo, p auth.Principal, site *store.Site) (bool, error) {
	if CanManage(p, site) {
		return true, nil
	}
	switch site.Visibility {
	case store.VisibilityPublic, "":
		return true, nil
	case store.VisibilityRestricted:
		// An anonymous visitor holds no grant, and asking with an empty user id would let any
		// repository that is loose about the empty string answer yes. Settle it here.
		if p.UserID == "" {
			return false, nil
		}
		ok, err := grants.Has(ctx, site.ID, p.UserID)
		if err != nil {
			// The error is the answer, and false goes with it so that a caller which reads the
			// boolean before the error still shuts the door.
			return false, err
		}
		return ok, nil
	default:
		return false, nil
	}
}
