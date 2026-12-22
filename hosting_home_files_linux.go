//go:build linux

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

var errHostingHomeEntryChanged = errors.New("website file or directory changed before the operation completed")

func openHostingHomeEntry(home, relative string, uid int) (*os.File, error) {
	fd, err := openHostingHomeDescriptor(home, relative, uid, false)
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	// Read through the authorized descriptor without resolving the original path again.
	return os.Open("/proc/self/fd/" + strconv.Itoa(fd))
}

func openHostingHomeMetadata(home, relative string, uid int) (*os.File, error) {
	fd, err := openHostingHomeDescriptor(home, relative, uid, true)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), filepath.Base(relative)), nil
}

func openHostingHomeDescriptor(home, relative string, uid int, metadataOnly bool) (int, error) {
	clean, err := cleanHostingHomePath(relative)
	if err != nil {
		return -1, err
	}
	root, err := openSecureRoot(home)
	if err != nil {
		return -1, err
	}
	defer unix.Close(root)
	fd, _, err := walkHostingHomePath(root, clean, uid, false, metadataOnly)
	return fd, err
}

func chmodHostingHomePath(home, relative string, uid int, modeText string) error {
	clean, err := cleanHostingHomeRequestPath(relative)
	if err != nil {
		return err
	}
	switch clean {
	case "", "public_html", "public_ftp", "tmp":
		return errors.New("managed website folder permissions are protected")
	}
	for _, component := range strings.Split(clean, "/") {
		if strings.HasPrefix(component, ".litecp-") {
			return os.ErrPermission
		}
	}
	if uid <= 0 {
		return os.ErrPermission
	}
	mode, err := parseSafeFileMode(modeText)
	if err != nil {
		return err
	}
	fd, err := openHostingHomeDescriptor(home, clean, uid, true)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	// Apply the mode to the held inode, even if it currently has no read permissions.
	return unix.Chmod("/proc/self/fd/"+strconv.Itoa(fd), uint32(mode.Perm()))
}

func cleanHostingHomePath(relative string) (string, error) {
	clean, err := cleanSecureRelative(relative)
	if err != nil {
		return "", err
	}
	first, _, _ := strings.Cut(clean, "/")
	if first != "." && first != "public_html" && !hostingPrivateEntryAllowed(first) {
		return "", os.ErrPermission
	}
	return clean, nil
}

func openHostingHomePath(root int, clean string, uid int, dirOnly bool) (int, unix.Stat_t, error) {
	return walkHostingHomePath(root, clean, uid, dirOnly, false)
}

func walkHostingHomePath(root int, clean string, uid int, dirOnly, metadataOnly bool) (int, unix.Stat_t, error) {
	fd, err := unix.Openat(root, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, unix.Stat_t{}, err
	}
	var info unix.Stat_t
	if clean == "." {
		err = unix.Fstat(fd, &info)
		if err != nil {
			_ = unix.Close(fd)
			return -1, info, err
		}
		return fd, info, nil
	}
	parts := strings.Split(clean, "/")
	for index, part := range parts {
		next, err := openHostingHomeChild(fd, part)
		_ = unix.Close(fd)
		if err != nil {
			return -1, info, err
		}
		fd = next
		if err := unix.Fstat(fd, &info); err != nil {
			_ = unix.Close(fd)
			return -1, info, err
		}
		finalComponent := index == len(parts)-1
		// A locked entry may be listed or repaired, while its ancestors still require normal access.
		inspectOnly := metadataOnly && finalComponent
		directory := info.Mode&unix.S_IFMT == unix.S_IFDIR && (inspectOnly || info.Mode&0500 == 0500)
		regular := !dirOnly && finalComponent && info.Mode&unix.S_IFMT == unix.S_IFREG &&
			info.Nlink == 1 && (inspectOnly || info.Mode&0400 != 0)
		if info.Uid != uint32(uid) || (!directory && !regular) {
			_ = unix.Close(fd)
			return -1, info, os.ErrPermission
		}
	}
	return fd, info, nil
}

type hostingHomeMutation struct {
	root, parent    int
	directory, name string
	home            string
	uid             int
}

func openHostingHomeMutation(home, relative string, uid int) (*hostingHomeMutation, error) {
	clean, err := cleanHostingHomePath(relative)
	if err != nil {
		return nil, err
	}
	switch clean {
	case ".", "public_html", "public_ftp", "tmp":
		return nil, os.ErrPermission
	}
	name := filepath.Base(clean)
	if err := validateFileName(name); err != nil {
		return nil, err
	}
	if uid <= 0 || strings.HasPrefix(name, ".litecp-") {
		return nil, os.ErrPermission
	}
	root, err := openSecureRoot(home)
	if err != nil {
		return nil, err
	}
	var rootInfo unix.Stat_t
	if err := unix.Fstat(root, &rootInfo); err != nil {
		_ = unix.Close(root)
		return nil, err
	}
	if rootInfo.Uid != 0 || rootInfo.Mode&0022 != 0 {
		_ = unix.Close(root)
		return nil, os.ErrPermission
	}
	directory := filepath.Dir(clean)
	parent, err := openHostingHomeWriteDirectory(root, directory, uid)
	if err != nil {
		_ = unix.Close(root)
		return nil, err
	}
	return &hostingHomeMutation{root: root, parent: parent, directory: directory, name: name, home: home, uid: uid}, nil
}

func openHostingHomeWriteDirectory(root int, directory string, uid int) (int, error) {
	pathFD, info, err := openHostingHomePath(root, directory, uid, true)
	if err != nil {
		return -1, err
	}
	defer unix.Close(pathFD)
	if directory != "." && info.Mode&0200 == 0 {
		return -1, os.ErrPermission
	}
	return unix.Openat(pathFD, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
}

func (path *hostingHomeMutation) close() {
	_ = unix.Close(path.parent)
	_ = unix.Close(path.root)
}

func (path *hostingHomeMutation) verifyParent() error {
	root, err := openSecureRoot(path.home)
	if err != nil {
		return errHostingHomeEntryChanged
	}
	defer unix.Close(root)
	var rootInfo unix.Stat_t
	if unix.Fstat(root, &rootInfo) != nil || rootInfo.Uid != 0 || rootInfo.Mode&0022 != 0 {
		return errHostingHomeEntryChanged
	}
	current, err := openHostingHomeWriteDirectory(root, path.directory, path.uid)
	if err != nil {
		return errHostingHomeEntryChanged
	}
	defer unix.Close(current)
	var heldInfo, currentInfo unix.Stat_t
	if unix.Fstat(path.parent, &heldInfo) != nil || unix.Fstat(current, &currentInfo) != nil ||
		heldInfo.Dev != currentInfo.Dev || heldInfo.Ino != currentInfo.Ino {
		return errHostingHomeEntryChanged
	}
	return nil
}

func (path *hostingHomeMutation) stagingDirectory() (int, func(), error) {
	token, err := randomToken(12)
	if err != nil {
		return -1, nil, err
	}
	name := ".litecp-write-" + safeSiteID(token)
	if err := unix.Mkdirat(path.root, name, 0700); err != nil {
		return -1, nil, err
	}
	fd, err := unix.Openat(path.root, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		_ = unix.Unlinkat(path.root, name, unix.AT_REMOVEDIR)
		return -1, nil, err
	}
	cleanup := func() {
		_ = unix.Close(fd)
		_ = unix.Unlinkat(path.root, name, unix.AT_REMOVEDIR)
	}
	// Keep files created here on the destination directory's SELinux type.
	// A website home and its public_html or tmp can have different types.
	var context [4096]byte
	length, err := unix.Fgetxattr(path.parent, "security.selinux", context[:])
	switch {
	case err == nil:
		err = unix.Fsetxattr(fd, "security.selinux", context[:length], 0)
	case errors.Is(err, unix.ENODATA), errors.Is(err, unix.ENOTSUP):
		err = nil
	}
	if err != nil {
		cleanup()
		return -1, nil, err
	}
	return fd, cleanup, nil
}

func uploadHostingHomeFile(home, relative string, uid, gid int, source io.Reader, maximum int64) (int64, error) {
	if gid <= 0 {
		return 0, os.ErrPermission
	}
	path, err := openHostingHomeMutation(home, relative, uid)
	if err != nil {
		return 0, err
	}
	defer path.close()
	staging, cleanup, err := path.stagingDirectory()
	if err != nil {
		return 0, err
	}
	defer cleanup()
	return secureWriteManagedAt(staging, path.parent, path.name, source, maximum, 0640, uid, gid, true, path.verifyParent)
}

func writeHostingHomeFile(home, relative string, uid int, source io.Reader, maximum int64) error {
	path, err := openHostingHomeMutation(home, relative, uid)
	if err != nil {
		return err
	}
	defer path.close()
	target, err := openHostingHomeChild(path.parent, path.name)
	if err != nil {
		return err
	}
	defer unix.Close(target)
	var original unix.Stat_t
	if err := unix.Fstat(target, &original); err != nil {
		return err
	}
	if original.Uid != uint32(uid) || original.Mode&unix.S_IFMT != unix.S_IFREG ||
		original.Mode&0600 != 0600 || original.Nlink != 1 {
		return os.ErrPermission
	}
	staging, cleanup, err := path.stagingDirectory()
	if err != nil {
		return err
	}
	defer cleanup()
	verify := func() error {
		if err := path.verifyParent(); err != nil {
			return err
		}
		var current unix.Stat_t
		if err := unix.Fstatat(path.parent, path.name, &current, unix.AT_SYMLINK_NOFOLLOW); err != nil ||
			current.Dev != original.Dev || current.Ino != original.Ino || current.Ctim != original.Ctim {
			return errHostingHomeEntryChanged
		}
		return nil
	}
	_, err = secureWriteManagedAt(staging, path.parent, path.name, source, maximum,
		os.FileMode(original.Mode).Perm(), int(original.Uid), int(original.Gid), false, verify)
	return err
}

func createHostingHomeDirectory(home, relative string, uid, gid int) error {
	if gid <= 0 {
		return os.ErrPermission
	}
	path, err := openHostingHomeMutation(home, relative, uid)
	if err != nil {
		return err
	}
	defer path.close()
	staging, cleanup, err := path.stagingDirectory()
	if err != nil {
		return err
	}
	defer cleanup()
	const name = "directory"
	if err := unix.Mkdirat(staging, name, 0750); err != nil {
		return err
	}
	defer unix.Unlinkat(staging, name, unix.AT_REMOVEDIR)
	if err := unix.Fchownat(staging, name, uid, gid, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if err := path.verifyParent(); err != nil {
		return err
	}
	if err := unix.Renameat2(staging, name, path.parent, path.name, unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	_ = unix.Fsync(path.parent)
	return nil
}

func openHostingHomeChild(parent int, name string) (int, error) {
	flags := unix.O_PATH | unix.O_NOFOLLOW | unix.O_CLOEXEC
	fd, err := unix.Openat2(parent, name, &unix.OpenHow{
		Flags: uint64(flags), Resolve: managedResolveFlags | unix.RESOLVE_NO_XDEV,
	})
	if !errors.Is(err, unix.ENOSYS) {
		return fd, err
	}
	// Older kernels can compare mount IDs on the held file descriptors.
	fd, err = unix.Openat(parent, name, flags, 0)
	if err != nil {
		return -1, err
	}
	parentMount, childMount := hostingHomeMountID(parent), hostingHomeMountID(fd)
	if parentMount == "" || parentMount != childMount {
		_ = unix.Close(fd)
		return -1, os.ErrPermission
	}
	return fd, nil
}

func hostingHomeMountID(fd int) string {
	info, err := os.ReadFile("/proc/self/fdinfo/" + strconv.Itoa(fd))
	if err == nil {
		for _, line := range strings.Split(string(info), "\n") {
			if value, ok := strings.CutPrefix(line, "mnt_id:"); ok {
				return strings.TrimSpace(value)
			}
		}
	}
	return ""
}
