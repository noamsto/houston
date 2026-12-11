//go:build !unix

package server

// mediaOpenFlags is 0 where the syscall package has no O_NOFOLLOW/O_NONBLOCK.
// The containment check is therefore the path-based one media.Resolve already
// made, before the open: a final path element swapped for a symlink after it
// ran is followed here, since nothing re-checks the path. Without O_NONBLOCK a
// swapped-in FIFO (where this platform has them) also blocks this open until a
// writer appears rather than failing at once. What still holds is the check on
// the opened descriptor: f.Stat() refuses anything that is not a regular file
// and anything over the size cap once the open has returned, and os.SameFile
// refuses a descriptor that is not the file media.Resolve admitted — which is
// what refuses a final component or an intermediate directory swapped for a
// symlink in the window before the open, with no flag to help.
func mediaOpenFlags() int { return 0 }
