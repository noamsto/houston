//go:build unix

package server

import "syscall"

// mediaOpenFlags are the open flags of a served media file: O_NOFOLLOW so the
// final path element cannot be a symlink (a file swapped for one after
// media.Resolve judged it opens as ELOOP and is refused), and O_NONBLOCK so a
// FIFO swapped in at that path cannot block the open forever. Neither changes
// reading a regular file — both flags are ignored for one.
func mediaOpenFlags() int { return syscall.O_NOFOLLOW | syscall.O_NONBLOCK }
