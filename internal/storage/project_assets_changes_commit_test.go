package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/retention"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/video-editor/internal/project"
)

type assetChangeAckConnector struct {
	base driver.Driver
	dsn  string
	lose *atomic.Bool
}

func (c assetChangeAckConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.base.Open(c.dsn)
	if err != nil {
		return nil, err
	}
	return assetChangeAckConn{conn, c.lose}, nil
}
func (c assetChangeAckConnector) Driver() driver.Driver { return c.base }

type assetChangeAckConn struct {
	driver.Conn
	lose *atomic.Bool
}

func (c assetChangeAckConn) Begin() (driver.Tx, error) {
	tx, err := c.Conn.Begin()
	if err != nil {
		return nil, err
	}
	return assetChangeAckTx{tx, c.lose}, nil
}
func (c assetChangeAckConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if conn, ok := c.Conn.(driver.ConnBeginTx); ok {
		tx, err := conn.BeginTx(ctx, opts)
		if err != nil {
			return nil, err
		}
		return assetChangeAckTx{tx, c.lose}, nil
	}
	return c.Begin()
}

type assetChangeAckTx struct {
	driver.Tx
	lose *atomic.Bool
}

func (t assetChangeAckTx) Commit() error {
	if err := t.Tx.Commit(); err != nil {
		return err
	}
	if t.lose.Swap(false) {
		return errors.New("synthetic lost source COMMIT acknowledgment")
	}
	return nil
}
func TestProjectAssetSourceUnknownCommitRecoversOnlyDurableMarker(t *testing.T) {
	for _, mode := range []string{"rename", "delete"} {
		t.Run(mode, func(t *testing.T) {
			s, h, files, ledger := projectAssetChangesFixture(t)
			ctx := context.Background()
			original, _ := files.Describe(ctx, h.plan.Owner, h.plan.Descriptor.AssetID)
			revision := currentAssetRevision(t, s, h)
			var path string
			if err := s.Projects.db.QueryRow(`SELECT file FROM pragma_database_list WHERE name='main'`).Scan(&path); err != nil {
				t.Fatal(err)
			}
			u := url.URL{Scheme: "file", Path: path}
			q := u.Query()
			q.Set("mode", "rw")
			q.Set("_txlock", "immediate")
			q.Add("_pragma", "foreign_keys(1)")
			q.Add("_pragma", "busy_timeout(5000)")
			u.RawQuery = q.Encode()
			var lose atomic.Bool
			wrapped := sql.OpenDB(assetChangeAckConnector{s.Projects.db.Driver(), u.String(), &lose})
			defer wrapped.Close()
			wrapped.SetMaxOpenConns(1)
			refs, err := retention.NewWithPolicy(wrapped, files, "video_reference_mutations", "video", project.ReferencePolicy{Exports: project.NewExportReferenceScopes()})
			if err != nil {
				t.Fatal(err)
			}
			copy := *s.Projects
			copy.db = wrapped
			copy.References = refs
			s.Projects = &copy
			calls := 0
			fresh := func(context.Context) error {
				calls++
				if calls == 2 {
					lose.Store(true)
				}
				return nil
			}
			if mode == "rename" {
				_, err = s.PatchAsset(ctx, h.plan.Owner, h.plan.Project, original.ID, assetPatchFor(t, revision, `"displayName":"confirmed name"`), fresh)
			} else {
				err = s.RemoveAsset(ctx, h.plan.Owner, h.plan.Project, original.ID, fresh)
			}
			var public *fault.Error
			if !errors.As(err, &public) || public.Code != "asset_change_unconfirmed" {
				t.Fatal(err)
			}
			var marker string
			if err = wrapped.QueryRow(`SELECT state FROM video_reference_mutations WHERE json_extract("change",'$.resource_kind')=?`, map[string]string{"rename": "file-name", "delete": "file-removal"}[mode]).Scan(&marker); err != nil || marker != "commit" {
				t.Fatal(marker, err)
			}
			pending, err := files.Describe(ctx, h.plan.Owner, original.ID)
			if err != nil || pending.DisplayName != original.DisplayName {
				t.Fatal("unknown source commit changed original early", pending, err)
			}
			if err = refs.RecoverExclusive(ctx); err != nil {
				t.Fatal(err)
			}
			if err = refs.ResumePending(ctx); err != nil {
				t.Fatal(err)
			}
			if err = refs.ResumePending(ctx); err != nil {
				t.Fatal("repeat acknowledgment", err)
			}
			if mode == "rename" {
				after, err := files.Describe(ctx, h.plan.Owner, original.ID)
				if err != nil || after.DisplayName != "confirmed name" || currentAssetRevision(t, s, h) != revision+1 {
					t.Fatal(after, err)
				}
			} else {
				if _, err = files.Describe(ctx, h.plan.Owner, original.ID); err == nil {
					t.Fatal("committed delete not delivered")
				}
				var n int
				if err = ledger.QueryRow(`SELECT count(*) FROM asset_file_deletions WHERE asset_id=?`, original.ID).Scan(&n); err != nil || n != 1 {
					t.Fatal("replayed physical deletion", n, err)
				}
			}
		})
	}
}
