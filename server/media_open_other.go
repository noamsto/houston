//go:build !unix

package server

// mediaOpenFlags is 0 where the syscall package has no O_NOFOLLOW/O_NONBLOCK:
// the descriptor is still judged at the point of use (only a regular file is
// served, within the size cap), but a file swapped for a symlink or a FIFO
// after media.Resolve is caught by Resolve's own Lstat rather than by the open.
func mediaOpenFlags() int { return 0 }
