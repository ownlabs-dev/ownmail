// Package backup writes and restores OwnMail's backups: a restorable
// archive of the data directory (`ownmail backup`) and the parts of a
// snapshot on a backup target (repo, target). Both hold a consistent copy
// of the database, the key that opens the secrets sealed in it, the mail
// service's data and the mail host's certificates: they contain secrets
// and must be kept as safe as the server itself.
//
// The parts of a snapshot are part of the stored format (#9):
//
//	ownmail.db   a consistent copy of the database (VACUUM INTO)
//	secret.key   the panzerschrank key
//	mail/        the mail service's data, in the same form as the part "mail"
//	             of other servers' backups in this format
//	tls/         the mail host's certificates and ACME account
package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/ownlabs-dev/panzerschrank"
	_ "modernc.org/sqlite" // VACUUM INTO

	"github.com/ownlabs-dev/ownmail/internal/backup/repo"
	"github.com/ownlabs-dev/ownmail/internal/store"
)

// Names of the parts in the data directory and in a snapshot.
const (
	// DBFile is the database's name inside the data directory.
	DBFile = "ownmail.db"
	// SecretKeyFile is the key that opens the sealed values in DBFile.
	SecretKeyFile = panzerschrank.KeyFile
	// MailDir holds the mail service's data.
	MailDir = "mail"
	// TLSDir holds the mail host's certificates and ACME account.
	TLSDir = "tls"
	// OtherServerDBFile is the database in the snapshots of the program
	// OwnMail came from, which uses the same backup format: a snapshot with
	// it instead of DBFile was made by that program. The name is stored
	// data in those backups; never change it.
	OtherServerDBFile = "ownpanel.db"
)

// mailDB is the mail service's index inside its data directory.
const mailDB = "mail.db"

// searchDB is the mail service's full-text index, left out of backups.
const searchDB = "search.db"

// MailConfigFile is the mail service's last configuration inside its data
// directory (and below MailDir in a snapshot): it names every mailbox's
// storage id and address.
const MailConfigFile = "config.json"

// RestoredMarker is the file the mail service looks for at start to learn
// that its data was restored (see internal/mail/storage).
const RestoredMarker = "restored"

// sqliteHeader starts every SQLite database file.
const sqliteHeader = "SQLite format 3\x00"

// Sources say what goes into an archive besides the database and the key.
type Sources struct {
	// NoMail leaves the mail data out.
	NoMail bool
	// ExceptMailboxes are storage ids of mailboxes whose messages,
	// calendars and contacts are left out (see WriteMailExcept).
	ExceptMailboxes []string
	// FromDatabase also leaves out the mailboxes the database sets to be
	// left out of backups.
	FromDatabase bool
}

// Create writes a tar.gz of the data directory to out (mode 0600, must not
// exist): the database copy, secret.key, tls and the mail data. It is safe
// while OwnMail runs: the databases are copied with VACUUM INTO.
func Create(dataDir, out string, src Sources) (err error) {
	tmp, err := os.MkdirTemp("", "ownmail-backup-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	dbCopy := filepath.Join(tmp, DBFile)
	if err := VacuumInto(filepath.Join(dataDir, DBFile), dbCopy); err != nil {
		return fmt.Errorf("copy database: %w", err)
	}

	f, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(out)
		}
	}()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	if err := addFile(tw, dbCopy, DBFile); err != nil {
		return err
	}
	if err := addFile(tw, filepath.Join(dataDir, SecretKeyFile), SecretKeyFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if !src.NoMail {
		except := src.ExceptMailboxes
		if src.FromDatabase {
			// The copy just made says which mailboxes are left out.
			st, err := store.Open(dbCopy)
			if err != nil {
				return fmt.Errorf("read the mailboxes left out of backups: %w", err)
			}
			ids, err := st.BackupExcludedMailboxes(context.Background())
			st.Close()
			if err != nil {
				return fmt.Errorf("read the mailboxes left out of backups: %w", err)
			}
			except = append(slices.Clone(except), ids...)
		}
		mail := func(w io.Writer) error {
			return WriteMailExcept(w, filepath.Join(dataDir, MailDir), except)
		}
		if _, err := os.Lstat(filepath.Join(dataDir, MailDir)); err == nil {
			if err := embedMail(tw, mail); err != nil {
				return fmt.Errorf("mail: %w", err)
			}
		}
	}
	if err := addTree(tw, filepath.Join(dataDir, TLSDir), TLSDir, false); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

// VacuumInto writes a consistent copy of the SQLite database at file to
// dest (which must not exist), mode 0600. It is safe while the database is
// in use.
func VacuumInto(file, dest string) error {
	if _, err := os.Stat(file); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", file+"?_pragma=busy_timeout(10000)")
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.Exec(`VACUUM INTO ?`, dest); err != nil {
		return err
	}
	return os.Chmod(dest, 0o600)
}

// WriteDB writes a consistent copy of the database in dataDir to w.
func WriteDB(w io.Writer, dataDir string) error {
	tmp, err := os.MkdirTemp("", "ownmail-db-backup-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	dbCopy := filepath.Join(tmp, DBFile)
	if err := VacuumInto(filepath.Join(dataDir, DBFile), dbCopy); err != nil {
		return err
	}
	f, err := os.Open(dbCopy)
	if err != nil {
		return err
	}
	defer f.Close()
	head := make([]byte, len(sqliteHeader))
	if _, err := io.ReadFull(f, head); err != nil || string(head) != sqliteHeader {
		return errors.New("the copy is not an SQLite database")
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, err = io.Copy(w, f)
	return err
}

// WriteKey copies the secret key in dataDir to w.
func WriteKey(w io.Writer, dataDir string) error {
	f, err := os.Open(filepath.Join(dataDir, SecretKeyFile))
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(w, io.LimitReader(f, 64<<10))
	return err
}

func addFile(tw *tar.Writer, path, name string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	return addEntry(tw, path, name, fi, false)
}

// WriteTree writes the directory root to w as an uncompressed tar stream
// with every entry under the name dir, in tree order. Every file carries
// its change time and inode (repo.IdentityRecords) for the backup cache.
// Files are opened without following links and copied up to the size they
// had when opened. A file that cannot be read, disappears, changes while
// it is read, or is a special file (socket, device) is reported in the
// stream (repo.PAXSkipped) instead of failing it; a missing root gives an
// empty stream, an unreadable one fails.
func WriteTree(w io.Writer, root, dir string) error {
	tw := tar.NewWriter(w)
	if err := addTree(tw, root, dir, true); err != nil {
		return err
	}
	return tw.Close()
}

// addTree adds the directory root recursively under the name dir; a missing
// root is skipped. With stream (the offsite backup), files carry
// repo.IdentityRecords (left out of the archive: tar programs warn about
// records they do not know) and what cannot be copied below root is
// reported (writeSkipped) instead of failing.
func addTree(tw *tar.Writer, root, dir string, stream bool) error {
	if _, err := os.Lstat(root); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		rel, rerr := filepath.Rel(root, path)
		if rerr != nil {
			return rerr
		}
		name := filepath.ToSlash(filepath.Join(dir, rel))
		if err != nil {
			if !stream || path == root {
				return err
			}
			return writeSkipped(tw, name, skipReason(err))
		}
		fi, err := d.Info()
		if err != nil {
			if stream && path != root {
				return writeSkipped(tw, name, skipReason(err))
			}
			return err
		}
		return addEntry(tw, path, name, fi, stream)
	})
}

// addEntry writes directories, regular files and symlinks; sockets and the
// like are skipped (and reported with stream).
func addEntry(tw *tar.Writer, path, name string, fi fs.FileInfo, stream bool) error {
	switch {
	case fi.Mode().IsRegular():
		return writeRegular(tw, path, name, stream, func(fi fs.FileInfo) (*tar.Header, error) {
			hdr, err := entryHeader(name, fi, "", stream)
			if err == nil && stream {
				hdr.PAXRecords = repo.IdentityRecords(fi)
			}
			return hdr, err
		})
	case fi.IsDir():
		hdr, err := entryHeader(name, fi, "", stream)
		if err != nil {
			return err
		}
		hdr.Name += "/"
		return tw.WriteHeader(hdr)
	case fi.Mode()&fs.ModeSymlink != 0:
		link, err := os.Readlink(path)
		if err != nil {
			if stream {
				return writeSkipped(tw, name, skipReason(err))
			}
			return err
		}
		hdr, err := entryHeader(name, fi, link, stream)
		if err != nil {
			return err
		}
		return tw.WriteHeader(hdr)
	}
	if stream {
		return writeSkipped(tw, name, skipSpecial)
	}
	return nil
}

func entryHeader(name string, fi fs.FileInfo, link string, stream bool) (*tar.Header, error) {
	hdr, err := tar.FileInfoHeader(fi, link)
	if err != nil {
		return nil, err
	}
	hdr.Name = name
	// No owner names: a restore gives everything to the user running it.
	hdr.Uname, hdr.Gname = "", ""
	if stream {
		// Keep the times exact, and drop what FileInfoHeader takes from the
		// system that the backup does not use.
		hdr.Format = tar.FormatPAX
		hdr.AccessTime, hdr.ChangeTime = time.Time{}, time.Time{}
	}
	return hdr, nil
}

// ExcludedMailboxes returns the storage ids of the mailboxes left out of
// backups in the database in dataDir, read from a consistent copy so it
// works while OwnMail runs. The command line honours them like the
// scheduled backups do.
func ExcludedMailboxes(ctx context.Context, dataDir string) ([]string, error) {
	tmp, err := os.MkdirTemp("", "ownmail-excluded-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	dbCopy := filepath.Join(tmp, DBFile)
	if err := VacuumInto(filepath.Join(dataDir, DBFile), dbCopy); err != nil {
		return nil, fmt.Errorf("read the mailboxes left out of backups: %w", err)
	}
	st, err := store.Open(dbCopy)
	if err != nil {
		return nil, fmt.Errorf("read the mailboxes left out of backups: %w", err)
	}
	defer st.Close()
	return st.BackupExcludedMailboxes(ctx)
}
