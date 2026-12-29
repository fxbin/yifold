package sqlite

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	modernsqlite "modernc.org/sqlite"
	"os"
	"path/filepath"
	"sync/atomic"
)

// LegacyFamilyPinnedJournalV1 owns a single already opened native Journal
// and a retained descriptor for its original regular file. The trusted
// App caller holds the workspace lease before selection/open and until Close.
// Child users borrow Journal; they do not open another named SQLite DB.
type LegacyFamilyPinnedJournalV1 struct {
	journal   *Journal
	connector *legacyFamilySingleConnectorV1
	file      *os.File
	path      string
	pin       os.FileInfo
}

func OpenLegacyFamilyPinnedJournalV1(path string) (*LegacyFamilyPinnedJournalV1, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, ErrConflict
	}
	dir := filepath.Dir(path)
	real, e := filepath.EvalSymlinks(dir)
	if e != nil || real != dir {
		return nil, errors.Join(ErrConflict, e)
	}
	pin, e := os.Lstat(path)
	var f *os.File
	if errors.Is(e, os.ErrNotExist) {
		// The held workspace lease already created the directory. Use an
		// exclusive first creation; no migration opens an unknown replacement.
		f, e = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if e != nil {
			return nil, e
		}
		pin, e = f.Stat()
	} else if e == nil && pin.Mode().IsRegular() {
		f, e = os.Open(path)
	}
	if e != nil || f == nil || pin == nil || !pin.Mode().IsRegular() {
		if f != nil {
			f.Close()
		}
		return nil, errors.Join(ErrConflict, e)
	}
	owner := &LegacyFamilyPinnedJournalV1{file: f, path: path, pin: pin}
	if e = owner.RequireCurrentV1(); e != nil {
		f.Close()
		return nil, e
	}
	connector, e := modernsqlite.NewConnector(path + "?_txlock=immediate")
	if e != nil {
		f.Close()
		return nil, e
	}
	only := &legacyFamilySingleConnectorV1{Connector: connector, owner: owner}
	owner.connector = only
	db := sql.OpenDB(only)
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	journal := &Journal{db: db}
	e = journal.migrate(context.Background())
	if e != nil {
		db.Close()
		f.Close()
		return nil, e
	}
	owner.journal = journal
	if e = owner.RequireCurrentV1(); e != nil {
		return nil, errors.Join(e, owner.Close())
	}
	return owner, nil
}

func (o *LegacyFamilyPinnedJournalV1) JournalV1() *Journal {
	if o == nil {
		return nil
	}
	return o.journal
}
func (o *LegacyFamilyPinnedJournalV1) RequireCurrentV1() error {
	if o == nil || o.file == nil || o.pin == nil {
		return ErrConflict
	}
	real, e := filepath.EvalSymlinks(o.path)
	if e != nil || real != o.path {
		return errors.Join(ErrConflict, e)
	}
	fd, e := o.file.Stat()
	if e != nil || !fd.Mode().IsRegular() || fd.Mode() != o.pin.Mode() || !os.SameFile(fd, o.pin) || !verifiedProcedureMarkerOwnerV1(o.file, fd) {
		return errors.Join(ErrConflict, e)
	}
	current, e := os.Lstat(o.path)
	if e != nil || !current.Mode().IsRegular() || current.Mode() != o.pin.Mode() || !os.SameFile(current, fd) {
		return errors.Join(ErrConflict, e)
	}
	return nil
}
func (o *LegacyFamilyPinnedJournalV1) PathV1() string {
	if o == nil {
		return ""
	}
	return o.path
}
func (o *LegacyFamilyPinnedJournalV1) Close() error {
	if o == nil {
		return nil
	}
	var e error
	if o.journal != nil {
		e = o.journal.Close()
		o.journal = nil
	}
	// Closing an extra descriptor before the SQLite connection could disturb
	// process scoped POSIX locks. Close it only after the Journal.
	if o.file != nil {
		e = errors.Join(e, o.file.Close())
		o.file = nil
	}
	return e
}

// database/sql may reconnect after driver.ErrBadConn unless the connector itself refuses. This physical root allows exactly one connection for its lifetime.
type legacyFamilySingleConnectorV1 struct {
	driver.Connector
	owner            *LegacyFamilyPinnedJournalV1
	used             atomic.Bool
	physicalConnects atomic.Uint64
}

func (c *legacyFamilySingleConnectorV1) Connect(ctx context.Context) (driver.Conn, error) {
	if !c.used.CompareAndSwap(false, true) {
		return nil, ErrConflict
	}
	if e := c.owner.RequireCurrentV1(); e != nil {
		return nil, e
	}
	c.physicalConnects.Add(1)
	conn, e := c.Connector.Connect(ctx)
	if e != nil {
		return nil, e
	}
	if e = c.owner.RequireCurrentV1(); e != nil {
		return nil, errors.Join(e, conn.Close())
	}
	return conn, nil
}
