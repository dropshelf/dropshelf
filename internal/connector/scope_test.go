package connector

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

func rel(db, schema, name string) Relation { return Relation{Database: db, Schema: schema, Name: name} }

// admits is a scope as a test on a relation it may read, directly or through a view.
func admits(entries []store.ScopeEntry, cat Catalog) func(Relation) bool {
	a := AdmitFor(Scope{Entries: entries}, cat)
	return func(r Relation) bool { return a.Direct(r) || a.Through(r) }
}

func TestScope(t *testing.T) {
	cat := Catalog{Relations: []CatalogRelation{
		{Relation: rel("", "marketing", "daily_signups")},
		{Relation: rel("", "sales", "revenue")},
		{Relation: rel("", "sales", "costs")},
		{Relation: rel("", "reporting", "signups_by_channel"), View: true, DependsOn: []Relation{rel("", "reporting", "base_view")}},
		{Relation: rel("", "reporting", "base_view"), View: true, DependsOn: []Relation{rel("", "marketing", "daily_signups"), rel("", "sales", "costs")}},
	}}
	allowed := admits([]store.ScopeEntry{{Schema: "marketing"}, {Schema: "sales", Table: "revenue"}, {Schema: "reporting", Table: "signups_by_channel"}}, cat)

	require.True(t, allowed(rel("", "marketing", "daily_signups")))
	require.True(t, allowed(rel("", "marketing", "added_tomorrow")), "a schema entry admits tables added later")
	require.True(t, allowed(rel("", "sales", "revenue")))
	require.False(t, allowed(rel("", "sales", "other")), "a table entry admits only itself")
	require.True(t, allowed(rel("", "reporting", "signups_by_channel")))
	require.True(t, allowed(rel("", "reporting", "base_view")), "a view brings what it reads")
	require.True(t, allowed(rel("", "sales", "costs")), "recursively")
	require.False(t, allowed(rel("", "reporting", "other")))
	require.False(t, allowed(rel("", "Marketing", "daily_signups")), "comparison is exact")

	viaSchema := AdmitFor(Scope{Entries: []store.ScopeEntry{{Schema: "reporting"}}}, cat)
	require.True(t, viaSchema.Through(rel("", "sales", "costs")), "a view admitted through its schema reads it")
	require.False(t, viaSchema.Direct(rel("", "sales", "costs")), "readable through the view only")
	require.False(t, viaSchema.Direct(rel("", "sales", "revenue")) || viaSchema.Through(rel("", "sales", "revenue")))

	out, _ := AdmitFor(Scope{Entries: []store.ScopeEntry{{Schema: "marketing"}, {Schema: "sales", Table: "revenue"}, {Schema: "reporting", Table: "signups_by_channel"}}}, cat).
		Allowed(Relations{rel("", "marketing", "x"), rel("", "hr", "salaries"), rel("", "sales", "other")}, nil)
	require.Equal(t, Relations{rel("", "hr", "salaries"), rel("", "sales", "other")}, out)

	sf := admits([]store.ScopeEntry{{Database: "ANALYTICS", Schema: "MARKETING"}}, Catalog{})
	require.True(t, sf(rel("ANALYTICS", "MARKETING", "SIGNUPS")))
	require.False(t, sf(rel("RAW", "MARKETING", "SIGNUPS")), "Snowflake entries carry their database")
	require.False(t, sf(rel("analytics", "marketing", "signups")), "no case folding")

	cycle := Catalog{Relations: []CatalogRelation{
		{Relation: rel("", "a", "v1"), View: true, DependsOn: []Relation{rel("", "a", "v2")}},
		{Relation: rel("", "a", "v2"), View: true, DependsOn: []Relation{rel("", "a", "v1")}},
	}}
	require.True(t, admits([]store.ScopeEntry{{Schema: "a", Table: "v1"}}, cycle)(rel("", "a", "v2")), "a dependency cycle terminates")
}

func TestRelationString(t *testing.T) {
	require.Equal(t, "sales.revenue", rel("", "sales", "revenue").String())
	require.Equal(t, "ANALYTICS.MARKETING.SIGNUPS", rel("ANALYTICS", "MARKETING", "SIGNUPS").String())
}
