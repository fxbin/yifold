// [INPUT]: 工作区本地已审阅草案的规范字节和精确前置修订。
// [OUTPUT]: 草案独立历史版本；不接普通 Workflow Registry。
// [POS]: 单库事务锁住比较与新版本插入，不修改已有版本。

package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"os"
	"path/filepath"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
)

const (
	// builderDraftApplicationID 区分草案版本库与其他 SQLite 状态。
	builderDraftApplicationID = 0x43425744
	// builderDraftSchemaVersion 是本库唯一受支持的版本。
	builderDraftSchemaVersion = 1
)

// BuilderDraftStore 保存仅可审阅的规范草案及摘要。
type BuilderDraftStore struct {
	db       *sql.DB
	existing bool
}

// BuilderDraftRecord 是持久化身份与有界的规范内容。
type BuilderDraftRecord struct {
	Revision uint64
	Digest   string
	Body     []byte
}

// OpenBuilderDraftStore 在只读状态下不创建文件，拒绝其他库或非普通文件。
func OpenBuilderDraftStore(ctx context.Context, path string, readOnly bool) (*BuilderDraftStore, error) {
	return openBuilderDraftStore(ctx, path, readOnly, nil)
}

// OpenExistingBuilderDraftStore 只打开已预留的原库，不走 SQLite 自动建库；
// 调用方持有原工作区租约并核对文件、回滚格式及无边车。
func OpenExistingBuilderDraftStore(ctx context.Context, path string, readOnly bool, expected os.FileInfo) (*BuilderDraftStore, error) {
	if expected == nil || ctx == nil || ctx.Err() != nil {
		return nil, ErrPersistedContent
	}
	return openBuilderDraftStore(ctx, path, readOnly, expected)
}

func openBuilderDraftStore(ctx context.Context, path string, readOnly bool, expected os.FileInfo) (*BuilderDraftStore, error) {
	existing := expected != nil
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil && (existing || readOnly || !os.IsNotExist(err)) {
		return nil, err
	}
	if err == nil && !info.Mode().IsRegular() {
		return nil, ErrPersistedContent
	}
	exactExisting := func() bool {
		actual, e := os.Lstat(path)
		canonical, ce := filepath.EvalSymlinks(path)
		return e == nil && ce == nil && canonical == path && actual.Mode().IsRegular() && expected != nil && os.SameFile(actual, expected) && actual.Mode() == expected.Mode()
	}
	if existing && !exactExisting() {
		return nil, ErrPersistedContent
	}
	query := "mode=ro&_pragma=busy_timeout(5000)"
	if !readOnly {
		query = "mode=rwc&_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=synchronous(FULL)"
		if existing {
			query = "mode=rw&_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=synchronous(FULL)"
		}
	} else if existing {
		query = "mode=ro&immutable=1"
	}
	db, err := sql.Open("sqlite", sqliteDSN(path, query))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	// Force the one actual connection and check the same expected inode before
	// any schema read/initialization. The caller also pins the original parent.
	if existing {
		if err := db.PingContext(ctx); err != nil || !exactExisting() {
			_ = db.Close()
			return nil, ErrPersistedContent
		}
	}
	if err := ensureBuilderDraftSchemaMode(ctx, db, readOnly, existing, existing && expected.Size() == 0); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &BuilderDraftStore{db: db, existing: existing}, nil
}

// Close 释放草案库连接。
func (store *BuilderDraftStore) Close() error { return store.db.Close() }

// ensureBuilderDraftSchema 仅初始化白名单空库，或打开精确已识别版本。
func ensureBuilderDraftSchema(ctx context.Context, db *sql.DB, readOnly bool) error {
	return ensureBuilderDraftSchemaMode(ctx, db, readOnly, false, false)
}

func builderDraftTableSQL() string {
	return fmt.Sprintf(`CREATE TABLE builder_draft_revisions (
  draft_id TEXT NOT NULL, revision INTEGER NOT NULL CHECK(revision > 0), digest TEXT NOT NULL,
  body BLOB NOT NULL CHECK(length(body) BETWEEN 1 AND %d), PRIMARY KEY(draft_id,revision))`, workflow.BuilderProposalLimit)
}

// The dedicated path is intentionally limited to the exact existing schema.
// In particular an AFTER INSERT trigger may not confer additional write authority.
func verifyExactBuilderDraftSchema(ctx context.Context, tx *sql.Tx) error {
	var id, version int
	if e := tx.QueryRowContext(ctx, "PRAGMA application_id").Scan(&id); e != nil {
		return e
	}
	if e := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); e != nil {
		return e
	}
	if id != builderDraftApplicationID || version != builderDraftSchemaVersion {
		return ErrPersistedContent
	}
	rows, e := tx.QueryContext(ctx, `SELECT type,name,tbl_name,rootpage,CASE WHEN sql IS NULL THEN NULL WHEN length(sql)<=4096 THEN sql ELSE '' END FROM sqlite_schema ORDER BY name LIMIT 3`)
	if e != nil {
		return e
	}
	defer rows.Close()
	pages := [2]int{}
	for i := 0; i < 2; i++ {
		if !rows.Next() {
			return ErrPersistedContent
		}
		var kind, name, table string
		var definition sql.NullString
		if e = rows.Scan(&kind, &name, &table, &pages[i], &definition); e != nil {
			return e
		}
		if table != "builder_draft_revisions" || pages[i] <= 1 {
			return ErrPersistedContent
		}
		if i == 0 {
			if kind != "table" || name != table || !definition.Valid || definition.String != builderDraftTableSQL() {
				return ErrPersistedContent
			}
		} else if kind != "index" || name != "sqlite_autoindex_builder_draft_revisions_1" || definition.Valid || pages[0] == pages[1] {
			return ErrPersistedContent
		}
	}
	if rows.Next() || rows.Err() != nil {
		return ErrPersistedContent
	}
	return nil
}

func ensureBuilderDraftSchemaMode(ctx context.Context, db *sql.DB, readOnly, exact, newEmpty bool) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id, version, count int
	if err := tx.QueryRowContext(ctx, "PRAGMA application_id").Scan(&id); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if id == builderDraftApplicationID && version == builderDraftSchemaVersion {
		if exact {
			if e := verifyExactBuilderDraftSchema(ctx, tx); e != nil {
				return e
			}
		}
		return tx.Commit()
	}
	if readOnly || id != 0 || version != 0 || exact && !newEmpty {
		return ErrPersistedContent
	}
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&count); err != nil {
		return err
	}
	if count != 0 {
		return ErrPersistedContent
	}
	schema := fmt.Sprintf("%s;\n  PRAGMA application_id=%d; PRAGMA user_version=%d;", builderDraftTableSQL(), builderDraftApplicationID, builderDraftSchemaVersion)
	if _, err := tx.ExecContext(ctx, schema); err != nil {
		return err
	}
	if exact {
		if e := verifyExactBuilderDraftSchema(ctx, tx); e != nil {
			return e
		}
	}
	return tx.Commit()
}

// Save 在同一写事务中比较最新版本，插入后不允许改写。
func (store *BuilderDraftStore) Save(ctx context.Context, id string, expected uint64, digest string, body []byte) (uint64, error) {
	if !workflow.DefinitionID(id).Valid() || expected >= math.MaxInt64 || len(body) == 0 || len(body) > workflow.BuilderProposalLimit || digest == "" {
		return 0, workflow.ErrConflict
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if store.existing {
		if e := verifyExactBuilderDraftSchema(ctx, tx); e != nil {
			return 0, e
		}
	}
	var latest uint64
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(max(revision),0) FROM builder_draft_revisions WHERE draft_id=?`, id).Scan(&latest); err != nil {
		return 0, err
	}
	if latest != expected {
		return 0, fmt.Errorf("%w: builder draft baseline changed", workflow.ErrConflict)
	}
	next := expected + 1
	if _, err := tx.ExecContext(ctx, `INSERT INTO builder_draft_revisions(draft_id,revision,digest,body) VALUES(?,?,?,?)`, id, next, digest, body); err != nil {
		return 0, err
	}
	return next, tx.Commit()
}

// Read 查询精确版本；revision 为零时读取最新，不创建记录。
func (store *BuilderDraftStore) Read(ctx context.Context, id string, revision uint64) (BuilderDraftRecord, error) {
	var record BuilderDraftRecord
	if !workflow.DefinitionID(id).Valid() || revision > math.MaxInt64 {
		return record, workflow.ErrConflict
	}
	query := `SELECT revision,digest,body FROM builder_draft_revisions WHERE draft_id=? AND (?=0 OR revision=?) ORDER BY revision DESC LIMIT 1`
	var row *sql.Row
	if store.existing {
		// A malformed existing DB must not make the dedicated cold reader materialize oversized rows.
		row = store.db.QueryRowContext(ctx, `SELECT revision,CASE WHEN typeof(digest)='text' AND length(digest)=71 THEN digest ELSE NULL END,CASE WHEN typeof(body)='blob' AND length(body) BETWEEN 1 AND ? THEN body ELSE NULL END FROM builder_draft_revisions WHERE draft_id=? AND (?=0 OR revision=?) ORDER BY revision DESC LIMIT 1`, workflow.BuilderProposalLimit, id, revision, revision)
	} else {
		row = store.db.QueryRowContext(ctx, query, id, revision, revision)
	}
	if err := row.Scan(&record.Revision, &record.Digest, &record.Body); err != nil {
		return record, err
	}
	if record.Revision == 0 || record.Digest == "" || len(record.Body) == 0 || len(record.Body) > workflow.BuilderProposalLimit {
		return BuilderDraftRecord{}, ErrPersistedContent
	}
	return record, nil
}
