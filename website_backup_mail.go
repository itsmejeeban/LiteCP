package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const websiteBackupMailVersion = 1

type websiteBackupMailbox struct {
	Address string `json:"address"`
	QuotaMB int    `json:"quotaMb"`
}

type websiteBackupMailMetadata struct {
	Version   int                    `json:"version"`
	ID        string                 `json:"id"`
	Domain    string                 `json:"domain"`
	Mailboxes []websiteBackupMailbox `json:"mailboxes"`
}

func (a *App) captureWebsiteBackupMail(ctx context.Context, site Site, componentDir string) (bool, error) {
	domain := site.Domain
	if validateMailDomain(domain) != nil || domain != strings.ToLower(domain) {
		return false, errors.New("invalid website mail domain")
	}
	domains, mailboxes, _ := a.store.MailConfig()
	managed := false
	for _, item := range domains {
		if item.Domain == domain {
			managed = true
			break
		}
	}
	if !managed {
		return false, nil
	}
	meta := websiteBackupMailMetadata{Version: websiteBackupMailVersion, Domain: domain}
	for _, mailbox := range mailboxes {
		if mailbox.Domain != domain {
			continue
		}
		meta.Mailboxes = append(meta.Mailboxes, websiteBackupMailbox{Address: mailbox.Address, QuotaMB: mailbox.QuotaMB})
	}
	if len(meta.Mailboxes) == 0 {
		return false, nil
	}
	id, err := randomToken(18)
	if err != nil {
		return false, err
	}
	meta.ID = safeSiteID(id)
	if err := validateWebsiteBackupMailMetadata(meta, site); err != nil {
		return false, err
	}
	sort.Slice(meta.Mailboxes, func(i, j int) bool { return meta.Mailboxes[i].Address < meta.Mailboxes[j].Address })
	if err := os.MkdirAll(filepath.Join(componentDir, "mailboxes"), 0700); err != nil {
		return false, err
	}
	uid, _, err := a.system.websiteBackupMailOwnership()
	if err != nil {
		return false, err
	}
	base, err := openWebsiteMailBackupRoot(a.system.migrationMailRoot())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if base != nil {
		defer base.Close()
	}
	budget := websiteMailBackupBudget{}
	for _, mailbox := range meta.Mailboxes {
		local := websiteMailboxLocalPart(mailbox.Address)
		dest := filepath.Join(componentDir, "mailboxes", local)
		if err := os.Mkdir(dest, 0700); err != nil {
			return false, err
		}
		if base == nil {
			continue
		}
		source, err := openWebsiteMailBackupPath(base, domain+"/"+local+"/Maildir", uid)
		if errors.Is(err, os.ErrNotExist) {
			continue // A registered mailbox may have no messages or Maildir yet.
		}
		if err != nil {
			return false, fmt.Errorf("open mailbox %s: %w", mailbox.Address, err)
		}
		err = copyWebsiteBackupMaildir(ctx, source, dest, uid, os.Getuid(), os.Getgid(), false, &budget)
		_ = source.Close()
		if err != nil {
			return false, fmt.Errorf("back up mailbox %s: %w", mailbox.Address, err)
		}
	}
	content, err := json.Marshal(meta)
	if err != nil {
		return false, err
	}
	if err := writeAtomic(filepath.Join(componentDir, "mail.json"), content, 0600); err != nil {
		return false, err
	}
	return true, nil
}

func (s *System) websiteBackupMailOwnership() (int, int, error) {
	if s.demo {
		return -1, os.Getgid(), nil
	}
	account, err := user.Lookup("vmail")
	if err != nil {
		return 0, 0, errors.New("install LiteCP mail hosting before handling mailbox backups")
	}
	uid, uidErr := strconv.Atoi(account.Uid)
	gid, gidErr := strconv.Atoi(account.Gid)
	if uidErr != nil || gidErr != nil || uid <= 0 || gid <= 0 {
		return 0, 0, errors.New("invalid vmail service identity")
	}
	return uid, gid, nil
}

func websiteMailboxLocalPart(address string) string {
	local, _, _ := strings.Cut(address, "@")
	return local
}

func validateWebsiteBackupMailMetadata(meta websiteBackupMailMetadata, site Site) error {
	if meta.Version != websiteBackupMailVersion || meta.Domain != site.Domain ||
		meta.Domain != strings.ToLower(meta.Domain) || validateMailDomain(meta.Domain) != nil ||
		len(meta.ID) != 24 || safeSiteID(meta.ID) != meta.ID || len(meta.Mailboxes) == 0 || len(meta.Mailboxes) > 10000 {
		return errors.New("mail backup metadata does not match the selected website domain")
	}
	seen := make(map[string]bool)
	for _, mailbox := range meta.Mailboxes {
		if mailbox.Address != strings.ToLower(mailbox.Address) ||
			strings.TrimSpace(mailbox.Address) != mailbox.Address ||
			validateMailboxAddress(mailbox.Address, meta.Domain) != nil ||
			mailbox.QuotaMB < 0 || mailbox.QuotaMB > 102400 || seen[mailbox.Address] {
			return errors.New("mail backup contains an invalid or duplicate mailbox")
		}
		seen[mailbox.Address] = true
	}
	return nil
}

func readWebsiteBackupMail(root *os.File, site Site) (websiteBackupMailMetadata, error) {
	var meta websiteBackupMailMetadata
	file, err := openWebsiteMailBackupEntry(root, "mail.json", -1)
	if err != nil {
		return meta, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 2<<20 {
		return meta, errors.New("invalid mail backup metadata file")
	}
	reader := json.NewDecoder(io.LimitReader(file, (2<<20)+1))
	reader.DisallowUnknownFields()
	if err := reader.Decode(&meta); err != nil {
		return meta, errors.New("cannot read mail backup metadata")
	}
	var extra json.RawMessage
	if err := reader.Decode(&extra); err != io.EOF {
		return meta, errors.New("mail backup contains extra metadata")
	}
	return meta, validateWebsiteBackupMailMetadata(meta, site)
}

func (a *App) inspectWebsiteBackupMail(ctx context.Context, site Site, componentDir string) ([]string, error) {
	root, err := openWebsiteMailBackupRoot(componentDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	meta, err := readWebsiteBackupMail(root, site)
	if err != nil {
		return nil, err
	}
	addresses := make([]string, 0, len(meta.Mailboxes))
	for _, mailbox := range meta.Mailboxes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		source, err := openWebsiteMailBackupPath(root, "mailboxes/"+websiteMailboxLocalPart(mailbox.Address), -1)
		if err != nil {
			return nil, fmt.Errorf("missing mailbox files for %s: %w", mailbox.Address, err)
		}
		_ = source.Close()
		addresses = append(addresses, mailbox.Address)
	}
	return addresses, nil
}

func (a *App) restoreWebsiteBackupMail(ctx context.Context, site Site, componentDir string) error {
	root, err := openWebsiteMailBackupRoot(componentDir)
	if err != nil {
		return err
	}
	defer root.Close()
	meta, err := readWebsiteBackupMail(root, site)
	if err != nil {
		return err
	}
	uid, gid, err := a.system.websiteBackupMailOwnership()
	if err != nil {
		return err
	}
	if a.system.demo {
		uid = os.Getuid()
	}
	plan := cpanelServicesPlan{}
	for _, record := range meta.Mailboxes {
		plan.Mailboxes = append(plan.Mailboxes, cpanelMailboxImport{Mailbox: Mailbox{
			ID: migrationServiceID(meta.ID, "website-backup-mail", site.ID+"/"+record.Address), Domain: meta.Domain,
			Address: record.Address, QuotaMB: record.QuotaMB, CreatedAt: time.Now().UTC(),
			PasswordHash: lockedMailboxPasswordHash,
		}})
	}
	if err := a.preflightMailboxRestore(plan.Mailboxes, "restoring website mailboxes"); err != nil {
		return err
	}
	base := a.system.migrationMailRoot()
	if err := os.MkdirAll(base, 0750); err != nil {
		return err
	}
	if err := secureEnsureManagedDirectory(base, meta.Domain, 0700, uid, gid); err != nil {
		return err
	}
	mailRoot, err := openWebsiteMailBackupRoot(base)
	if err != nil {
		return err
	}
	defer mailRoot.Close()
	domainRoot, err := openWebsiteMailBackupPath(mailRoot, meta.Domain, uid)
	if err != nil {
		return err
	}
	defer domainRoot.Close()
	// The stage is on the mail filesystem. Files are published without replacing
	// an existing mailbox. A marker allows a retry after an interrupted import.
	stage, err := os.MkdirTemp(base, ".litecp-mail-restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	budget := websiteMailBackupBudget{}
	var candidates []string
	for _, item := range plan.Mailboxes {
		if err := ctx.Err(); err != nil {
			return err
		}
		local := websiteMailboxLocalPart(item.Mailbox.Address)
		if _, err := os.Lstat(filepath.Join(base, meta.Domain, local)); err == nil {
			continue // Preflight verified an existing item belongs to this restore.
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := a.stageWebsiteBackupMailbox(ctx, root, stage, local, item.Mailbox.ID, uid, gid, &budget); err != nil {
			return fmt.Errorf("stage mailbox %s: %w", item.Mailbox.Address, err)
		}
		candidates = append(candidates, local)
	}
	if err := a.preflightMailboxRestore(plan.Mailboxes, "restoring website mailboxes"); err != nil {
		return err
	}
	for _, local := range candidates {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := secureRenameManaged(base, filepath.ToSlash(filepath.Join(filepath.Base(stage), local)), meta.Domain+"/"+local); err != nil {
			return fmt.Errorf("install mailbox %s@%s: %w", local, meta.Domain, err)
		}
	}
	oldDomains, oldBoxes, aliases := a.store.MailConfig()
	if err := a.store.addCPanelMailboxes(plan.Mailboxes); err != nil {
		return err
	}
	domains, boxes, _ := a.store.MailConfig()
	if err := a.system.SyncMailConfig(ctx, domains, boxes, aliases); err != nil {
		_ = a.system.SyncMailConfig(context.Background(), oldDomains, oldBoxes, aliases)
		return fmt.Errorf("mailbox data retained; mail configuration needs retry: %w", err)
	}
	return nil
}

func (a *App) stageWebsiteBackupMailbox(ctx context.Context, root *os.File, stage, local, id string, uid, gid int, budget *websiteMailBackupBudget) error {
	source, err := openWebsiteMailBackupPath(root, "mailboxes/"+local, -1)
	if err != nil {
		return err
	}
	defer source.Close()
	if err := secureEnsureManagedDirectory(stage, local+"/Maildir", 0700, uid, gid); err != nil {
		return err
	}
	dest := filepath.Join(stage, local, "Maildir")
	if err := copyWebsiteBackupMaildir(ctx, source, dest, -1, uid, gid, true, budget); err != nil {
		return err
	}
	for _, name := range []string{"cur", "new", "tmp"} {
		if err := secureEnsureManagedDirectory(dest, name, 0700, uid, gid); err != nil {
			return err
		}
	}
	return writeAtomic(filepath.Join(stage, local, ".litecp-import"), []byte(id), 0600)
}

type websiteMailBackupBudget struct {
	members int
	bytes   int64
}

func (b *websiteMailBackupBudget) add(size int64) error {
	if size < 0 || b.members >= maxBackupMembers || size > folderMigrationExtractLimit-b.bytes {
		return errors.New("mail backup component exceeds its safety limits")
	}
	b.members++
	b.bytes += size
	return nil
}

var encodeWebsiteMailName = strings.NewReplacer("%", "%25", ":", "%3A")

func websiteMailBackupName(name string, restore bool) (string, error) {
	if restore {
		raw, err := url.PathUnescape(name)
		if err != nil || encodeWebsiteMailName.Replace(raw) != name {
			return "", errors.New("invalid encoded Maildir name")
		}
		name = raw
	}
	if validateFileName(name) != nil {
		return "", errors.New("invalid Maildir filename")
	}
	if !restore {
		name = encodeWebsiteMailName.Replace(name)
		if len(name) > 255 {
			return "", errors.New("encoded Maildir filename is too long")
		}
	}
	return name, nil
}

func copyWebsiteBackupMaildir(ctx context.Context, source *os.File, destination string, sourceUID, targetUID, targetGID int, restore bool, budget *websiteMailBackupBudget) error {
	copier := websiteMailBackupCopier{ctx: ctx, destination: destination, sourceUID: sourceUID, uid: targetUID, gid: targetGID, restore: restore, budget: budget}
	return copier.copyFolder(source, "", true)
}

type websiteMailBackupCopier struct {
	ctx         context.Context
	destination string
	sourceUID   int
	uid, gid    int
	restore     bool
	budget      *websiteMailBackupBudget
}

func (c websiteMailBackupCopier) copyFolder(source *os.File, relative string, root bool) error {
	if err := c.budget.add(0); err != nil {
		return err
	}
	return c.each(source, func(entry os.DirEntry) error {
		name := entry.Name()
		if name == "cur" || name == "new" {
			dir, err := openWebsiteMailBackupEntry(source, name, c.sourceUID)
			if !c.restore && errors.Is(err, os.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			defer dir.Close()
			target := filepath.ToSlash(filepath.Join(relative, name))
			if err := secureEnsureManagedDirectory(c.destination, target, 0700, c.uid, c.gid); err != nil {
				return err
			}
			return c.each(dir, func(message os.DirEntry) error {
				return c.copyFile(dir, message.Name(), target, folderMigrationExtractLimit)
			})
		}
		if (root && name == "subscriptions") || name == "dovecot-keywords" {
			return c.copyFile(source, name, relative, 1<<20)
		}
		if root && entry.IsDir() && strings.HasPrefix(name, ".") {
			target, err := websiteMailBackupName(name, c.restore)
			if err != nil {
				return err
			}
			dir, err := openWebsiteMailBackupEntry(source, name, c.sourceUID)
			if !c.restore && errors.Is(err, os.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			defer dir.Close()
			if err := secureEnsureManagedDirectory(c.destination, target, 0700, c.uid, c.gid); err != nil {
				return err
			}
			if err := c.copyFolder(dir, target, false); err != nil {
				return err
			}
			if c.restore {
				for _, storage := range []string{"cur", "new", "tmp"} {
					if err := secureEnsureManagedDirectory(c.destination, target+"/"+storage, 0700, c.uid, c.gid); err != nil {
						return err
					}
				}
			}
			return nil
		}
		if c.restore {
			return errors.New("mail backup contains a path outside its mailbox message scope")
		}
		return nil // Dovecot recreates indexes and Maildir temporary files.
	})
}

func (c websiteMailBackupCopier) each(dir *os.File, handle func(os.DirEntry) error) error {
	for {
		if err := c.ctx.Err(); err != nil {
			return err
		}
		entries, readErr := dir.ReadDir(128)
		for _, entry := range entries {
			if err := c.ctx.Err(); err != nil {
				return err
			}
			if err := handle(entry); err != nil {
				return err
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

func (c websiteMailBackupCopier) copyFile(dir *os.File, name, relative string, max int64) error {
	target, err := websiteMailBackupName(name, c.restore)
	if err != nil {
		return err
	}
	input, err := openWebsiteMailBackupEntry(dir, name, c.sourceUID)
	if !c.restore && errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer input.Close()
	before, err := input.Stat()
	if err != nil {
		return err
	}
	if !before.Mode().IsRegular() || before.Size() > max {
		return errors.New("mail backup contains an unsupported or oversized message")
	}
	if err := c.budget.add(before.Size()); err != nil {
		return err
	}
	target = filepath.ToSlash(filepath.Join(relative, target))
	reader := migrationContextReader{c.ctx, input}
	size, err := secureWriteManagedNoReplace(c.destination, target, reader, before.Size(), 0600, c.uid, c.gid)
	if err != nil {
		return err
	}
	after, err := input.Stat()
	if err != nil {
		return err
	}
	if size != before.Size() || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return errors.New("mail data changed while being copied")
	}
	return nil
}

func openWebsiteMailBackupPath(root *os.File, relative string, uid int) (*os.File, error) {
	current := root
	for _, name := range strings.Split(relative, "/") {
		next, err := openWebsiteMailBackupEntry(current, name, uid)
		if current != root {
			_ = current.Close()
		}
		if err != nil {
			return nil, err
		}
		info, err := next.Stat()
		if err != nil || !info.IsDir() {
			_ = next.Close()
			return nil, errors.New("mail backup path is not a directory")
		}
		current = next
	}
	return current, nil
}
