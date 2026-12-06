package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"
	"golang.org/x/sync/errgroup"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/store"
	"github.com/dropshelf/dropshelf/internal/store/postgres"
)

const (
	// markerEmail is the first member's address. A database that holds it has been seeded.
	markerEmail = "load-0@load.invalid"
	adminEmail  = "load-admin@load.invalid"
	// cookieLife matches the load stack's auth.session.ttl. The server renews a cookie past half its
	// life, and every run mints the cookies again before it starts, so a run sees no renewals.
	cookieLife = 24 * time.Hour
	// loadPort is the host port the load stack publishes Postgres on (LOAD_PG_PORT's default).
	loadPort = "15432"
	// seedWorkers is how many transactions the seeder runs at once, under the pool's 16.
	seedWorkers = 8
	seedBatch   = 200
)

type seedOptions struct {
	db, base, metrics, secret, out      string
	members, drops, real, docs, viewers int
	commentsPerDrop, commentedOneIn     int
	force                               bool
}

// plannedMember is a member before it is written: what the seed file will say, and what only the
// database is told.
type plannedMember struct {
	SeedMember
	tokenHash, tokenPrefix string
	admin                  bool
}

// checkTarget refuses a database that is not the load stack's. The seeder writes thousands of rows
// and nothing removes them but dropping the volume, so the mistake it guards against is the default
// port, where a development stack's database listens.
func checkTarget(dbURL string, force bool) error {
	u, err := url.Parse(dbURL)
	if err != nil {
		return fmt.Errorf("-db: %w", err)
	}
	if force {
		return nil
	}
	port := u.Port()
	if port == "" {
		port = "5432"
	}
	if port != loadPort {
		return fmt.Errorf("-db is on port %s, and the load stack publishes Postgres on %s: this would fill another database with load members and drops; pass -force if that is what you mean", port, loadPort)
	}
	return nil
}

// planMembers builds n members, none of them an admin, each with a token and both cookies minted as
// the server would mint them at now.
func planMembers(n int, codec *auth.Codec, now time.Time) ([]plannedMember, error) {
	out := make([]plannedMember, 0, n)
	for i := range n {
		m, err := planMember(fmt.Sprintf("load-%d@load.invalid", i), codec, now)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

// sameStack checks that a seed file belongs to the database it is about to be used with: its
// first member is the marker member there. A file left from a stack that has since been removed
// names members who no longer exist.
func sameStack(f *SeedFile, markerID string) error {
	if len(f.Members) == 0 {
		return errors.New("the seed file names no members: remove it and the stack (make load-data-down) and start a fresh one")
	}
	if f.Members[0].ID != markerID {
		return errors.New("the seed file is from another stack, its first member is not this database's: remove it and the stack (make load-data-down) and start a fresh one")
	}
	return nil
}

// remint gives the admin and every member both cookies again, as the server would mint them at
// now. Tokens are left alone: they last a month, and only their hashes are stored.
func remint(f *SeedFile, codec *auth.Codec, now time.Time) error {
	fresh := func(m *SeedMember) (err error) {
		claims := auth.SessionClaims{UserID: m.ID, IssuedAt: now.Unix(), ExpiresAt: now.Add(cookieLife).Unix()}
		if m.Session, err = codec.Seal(auth.CookieSession, claims); err != nil {
			return err
		}
		m.Visitor, err = codec.Seal(auth.CookieVisitor, claims)
		return err
	}
	if err := fresh(&f.Admin); err != nil {
		return err
	}
	for i := range f.Members {
		if err := fresh(&f.Members[i]); err != nil {
			return err
		}
	}
	return nil
}

func planMember(email string, codec *auth.Codec, now time.Time) (plannedMember, error) {
	token, hash, prefix, err := auth.NewToken()
	if err != nil {
		return plannedMember{}, err
	}
	m := plannedMember{SeedMember: SeedMember{ID: ulid.Make().String(), Email: email, Token: token}, tokenHash: hash, tokenPrefix: prefix}
	claims := auth.SessionClaims{UserID: m.ID, IssuedAt: now.Unix(), ExpiresAt: now.Add(cookieLife).Unix()}
	if m.Session, err = codec.Seal(auth.CookieSession, claims); err != nil {
		return plannedMember{}, err
	}
	if m.Visitor, err = codec.Seal(auth.CookieVisitor, claims); err != nil {
		return plannedMember{}, err
	}
	return m, nil
}

func runSeed(args []string) error {
	var o seedOptions
	fs := flag.NewFlagSet("seed", flag.ContinueOnError)
	fs.StringVar(&o.db, "db", "postgres://dropshelf:dropshelf@127.0.0.1:"+loadPort+"/dropshelf?sslmode=disable", "the load stack's Postgres, reached directly and not through the proxy")
	fs.StringVar(&o.base, "base", "http://drop.localhost:18080", "the load stack's public base URL")
	fs.StringVar(&o.metrics, "metrics", "http://127.0.0.1:19090", "the load stack's metrics listener")
	fs.StringVar(&o.secret, "secret", "0123456789abcdef0123456789abcdef-dev-only", "the stack's auth.session.secrets value, to mint cookies with")
	fs.StringVar(&o.out, "out", "test/load/seed.json", "where the seed file is written")
	fs.IntVar(&o.members, "members", 1000, "members to create")
	fs.IntVar(&o.drops, "drops", 10000, "filler drops to create, as rows, for the listings")
	fs.IntVar(&o.real, "real", 5, "drops to publish through the API, of each kind: public, restricted, data")
	fs.IntVar(&o.docs, "docs", 500, "documents to write into each data drop")
	fs.IntVar(&o.viewers, "viewers", 50, "members added to each restricted drop")
	fs.IntVar(&o.commentsPerDrop, "comments", 3, "comments on a filler drop that has any")
	fs.IntVar(&o.commentedOneIn, "commented-one-in", 10, "one filler drop in this many has comments")
	fs.BoolVar(&o.force, "force", false, "seed a database that is not on the load stack's port")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := checkTarget(o.db, o.force); err != nil {
		return err
	}
	if o.members < 3*o.real+o.viewers {
		return fmt.Errorf("-members %d is too few: %d drops of each kind need an owner each and %d viewers who own none of them", o.members, o.real, o.viewers)
	}
	base, err := url.Parse(o.base)
	if err != nil {
		return fmt.Errorf("-base: %w", err)
	}

	st, err := postgres.Open(o.db)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	ctx := context.Background()

	codec, err := auth.NewCodec([]string{o.secret}, base.Scheme == "https", base.Hostname())
	if err != nil {
		return err
	}
	switch marker, err := st.Users().GetByEmail(ctx, markerEmail); {
	case err == nil:
		f, readErr := readSeedFile(o.out)
		if readErr != nil {
			return fmt.Errorf("the database is seeded but %s cannot be read (%w), and tokens are stored hashed so it cannot be written again: remove the stack (make load-data-down) and start a fresh one", o.out, readErr)
		}
		if err := sameStack(f, marker.ID); err != nil {
			return fmt.Errorf("%s: %w", o.out, err)
		}
		// The members and drops stay as they are. The cookies are minted again, because they
		// last a day and a stack is kept for longer than that.
		if err := remint(f, codec, time.Now()); err != nil {
			return err
		}
		if err := writeSeedFile(o.out, f); err != nil {
			return err
		}
		fmt.Printf("already seeded: %s exists in the database, and %s has fresh cookies for its %d members\n", markerEmail, o.out, len(f.Members))
		return nil
	case !errors.Is(err, store.ErrNotFound):
		return err
	}
	now := time.Now()
	members, err := planMembers(o.members, codec, now)
	if err != nil {
		return err
	}
	admin, err := planMember(adminEmail, codec, now)
	if err != nil {
		return err
	}
	admin.admin = true

	started := time.Now()
	if err := insertMembers(ctx, st, append(append([]plannedMember{}, members...), admin), now); err != nil {
		return fmt.Errorf("members: %w", err)
	}
	fmt.Printf("%d members and one admin in %s\n", len(members), time.Since(started).Round(time.Millisecond))

	started = time.Now()
	filler, err := insertFiller(ctx, st, members, o, now)
	if err != nil {
		return fmt.Errorf("filler drops: %w", err)
	}
	fmt.Printf("%d filler drops in %s\n", len(filler), time.Since(started).Round(time.Millisecond))

	started = time.Now()
	file := &SeedFile{Base: strings.TrimRight(o.base, "/"), Metrics: strings.TrimRight(o.metrics, "/"), Admin: admin.SeedMember, Filler: filler, Files: siteFiles()}
	for _, m := range members {
		file.Members = append(file.Members, m.SeedMember)
	}
	if err := publishReal(ctx, newClient(file.Base), file, o); err != nil {
		return fmt.Errorf("published drops: %w", err)
	}
	fmt.Printf("%d public, %d restricted and %d data drops published in %s\n", len(file.Public), len(file.Restricted), len(file.Data), time.Since(started).Round(time.Millisecond))

	if err := writeSeedFile(o.out, file); err != nil {
		return err
	}
	fmt.Println("seed file written to", o.out)
	return nil
}

// inBatches runs fn over [0, n) in transactions of seedBatch rows, seedWorkers at a time. A row at a
// time would be one round trip each for tens of thousands of rows; one transaction for all of them
// would hold a single connection for the whole seed.
func inBatches(ctx context.Context, st store.Store, n int, fn func(tx store.Store, i int) error) error {
	g, ctx := errgroup.WithContext(ctx)
	g.SetLimit(seedWorkers)
	for from := 0; from < n; from += seedBatch {
		to := min(from+seedBatch, n)
		g.Go(func() error {
			return st.Tx(ctx, func(tx store.Store) error {
				for i := from; i < to; i++ {
					if err := fn(tx, i); err != nil {
						return fmt.Errorf("row %d: %w", i, err)
					}
				}
				return nil
			})
		})
	}
	return g.Wait()
}

func insertMembers(ctx context.Context, st store.Store, members []plannedMember, now time.Time) error {
	return inBatches(ctx, st, len(members), func(tx store.Store, i int) error {
		m := members[i]
		name := "Load member " + strings.TrimSuffix(strings.TrimPrefix(m.Email, "load-"), "@load.invalid")
		if err := tx.Users().Create(ctx, &store.User{ID: m.ID, Email: m.Email, Name: name, IsAdmin: m.admin, Groups: []string{}, CreatedAt: now, LastLoginAt: now}); err != nil {
			return err
		}
		return tx.Tokens().Create(ctx, &store.Token{ID: ulid.Make().String(), UserID: m.ID, Name: "load run", TokenHash: m.tokenHash,
			Prefix: m.tokenPrefix, ExpiresAt: now.Add(30 * 24 * time.Hour), CreatedAt: now})
	})
}

// insertFiller writes the drops that exist to be listed: a row, one live version and, on some, a
// few comments. Nothing is uploaded for them, so they must never be asked for on a drop host; they
// keep forever, so the reaper has nothing to do with them either. Their ages are spread a minute
// apart, newest first, so a listing ordered by time has an order to find.
func insertFiller(ctx context.Context, st store.Store, members []plannedMember, o seedOptions, now time.Time) ([]string, error) {
	slugs := make([]string, o.drops)
	err := inBatches(ctx, st, o.drops, func(tx store.Store, i int) error {
		owner := members[i%len(members)]
		at := now.Add(-time.Duration(i) * time.Minute)
		name := fmt.Sprintf("Load filler %d", i)
		visibility := store.VisibilityPublic
		if i%5 == 4 {
			visibility = store.VisibilityRestricted
		}
		drop := &store.Drop{ID: ulid.Make().String(), Slug: fmt.Sprintf("load-f-%d", i), Type: store.TypeSite, OwnerID: owner.ID,
			Visibility: visibility, Name: &name, CreatedAt: at, UpdatedAt: at}
		if err := tx.Drops().Create(ctx, drop); err != nil {
			return err
		}
		deploy := &store.Deploy{ID: ulid.Make().String(), DropID: drop.ID, Status: store.DeployLive, FileCount: len(siteFiles()) + 1,
			TotalBytes: 600 << 10, Source: "api", CreatedBy: owner.ID, CreatedAt: at, FinishedAt: &at}
		if err := tx.Deploys().Create(ctx, deploy); err != nil {
			return err
		}
		switch ok, err := tx.Drops().SetCurrentDeploy(ctx, drop.ID, deploy.ID, nil, at); {
		case err != nil:
			return err
		case !ok:
			return fmt.Errorf("version 1 of %s was not made current", drop.Slug)
		}
		if o.commentedOneIn > 0 && i%o.commentedOneIn == 0 {
			for c := range o.commentsPerDrop {
				by := members[(i+c+1)%len(members)]
				comment := &store.Comment{ID: ulid.Make().String(), DropID: drop.ID, UserID: by.ID, Body: fmt.Sprintf("Load comment %d on filler %d.", c, i),
					CreatedAt: at.Add(time.Duration(c+1) * time.Second), Version: &deploy.Version}
				if err := tx.Social().AddComment(ctx, comment); err != nil {
					return err
				}
			}
		}
		slugs[i] = drop.Slug
		return nil
	})
	return slugs, err
}
