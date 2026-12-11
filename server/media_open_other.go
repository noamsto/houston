//go:build !unix

package server

// mediaOpenFlags is 0 where the syscall package has no O_NOFOLLOW/O_NONBLOCK.
// Containment is then only the path-based check media.Resolve made before the
// open, so a path element swapped for a symlink after it ran is followed here;
// without O_NONBLOCK a swapped-in FIFO also blocks this open until a writer
// appears. The descriptor is still judged once the open returns: f.Stat()
// refuses anything not a regular file and anything over the size cap, and
// os.SameFile refuses a descriptor that is not the file Resolve admitted.
func mediaOpenFlags() int { return 0 }
