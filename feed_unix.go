//go:build unix

package main

import "syscall"

// Avoid blocking if a feed is replaced by a FIFO between Stat and Open.
const nonblock = syscall.O_NONBLOCK
