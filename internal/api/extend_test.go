package api

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/store"
)

// These tests run with the connector's registries holding one more grant kind, policy and visitor
// parameter than the built-in ones, so the paths a registered kind, a policy that holds and a list
// parameter take are covered: crew (a grant naming one of a member's groups), held (a policy that
// holds every new query and tells the admins) and :viewer_crews (the visitor's groups as a list).
func TestMain(m *testing.M) {
	// The checked-in document is the one with nothing registered, so it is built before the test
	// registrations; TestCheckedInOpenAPIIsCurrent compares this.
	var err error
	if checkedInDocument, err = OpenAPIYAML("https://drop.example.com"); err != nil {
		panic(err)
	}
	registerTestExtensions()
	os.Exit(m.Run())
}

// checkedInDocument is api/openapi.yaml as make openapi writes it.
var checkedInDocument []byte

func registerTestExtensions() {
	connector.RegisterGrantKind(connector.GrantKind{Name: "crew", Form: "crew:<name>", Describe: "a crew (crew)", Rank: 1, HasValue: true,
		Canonical: func(v string) (string, error) {
			if v = strings.TrimSpace(v); v == "" {
				return "", errors.New("A crew's grant names the crew.")
			}
			return v, nil
		},
		Match: func(w connector.Who, v string) bool { return slices.Contains(w.Groups, v) }})
	connector.RegisterPolicy(connector.Policy{Name: "held", Describe: "waits for an admin to approve each", Holds: true,
		OnHold: func(ctx context.Context, tx store.Store, h connector.Held) error {
			all, err := tx.Users().List(ctx)
			if err != nil {
				return err
			}
			for _, u := range all {
				if u.IsAdmin && u.DisabledAt == nil {
					n := &store.Notification{ID: ulid.Make().String(), UserID: u.ID, Kind: "query_held", DropID: h.DropID, ActorID: h.DeployerID,
						QuerySourceID: h.Source.ID, QueryHash: h.Query.SQLHash, QueryName: h.Query.Name, Excerpt: h.Source.Name, CreatedAt: h.Now}
					if err := tx.Notifications().Notify(ctx, n, 10*time.Minute); err != nil {
						return err
					}
				}
			}
			return nil
		}})
	connector.RegisterViewerParam(connector.ViewerParam{Name: "viewer_crews", List: true, Value: func(v connector.Viewer) any {
		if v.User == nil {
			return []string{}
		}
		return v.User.Groups
	}})
	RegisterNotificationKind("query_held")
}
