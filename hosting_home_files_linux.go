//go:build linux

package main

import (
	"errors"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func openHostingHomeEntry(home, relative string, uid int) (*os.File, error) {
	clean, err := cleanSecureRelative(relative)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(clean, "/")
	if clean != "." && parts[0] != "public_html" && !hostingPrivateEntryAllowed(parts[0]) {
		return nil, os.ErrPermission
	}
	fd, err := openSecureRoot(home)
	if err != nil {
		return nil, err
	}
	defer func() { _ = unix.Close(fd) }()
	if clean != "." {
		for index, part := range parts {
			next, err := openHostingHomeChild(fd, part)
			if err != nil {
				return nil, err
			}
			_ = unix.Close(fd)
			fd = next
			var info unix.Stat_t
			if err := unix.Fstat(fd, &info); err != nil {
				return nil, err
			}
			if info.Uid != uint32(uid) || info.Mode&0400 == 0 {
				return nil, os.ErrPermission
			}
			switch info.Mode & unix.S_IFMT {
			case unix.S_IFDIR:
				if info.Mode&0100 == 0 {
					return nil, os.ErrPermission
				}
			case unix.S_IFREG:
				if index != len(parts)-1 || info.Nlink != 1 {
					return nil, os.ErrPermission
				}
			default:
				return nil, os.ErrPermission
			}
		}
	}
	// Read the authorized inode through its held descriptor, without resolving
	// the original path again or opening an unchecked special file.
	return os.Open("/proc/self/fd/" + strconv.Itoa(fd))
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
