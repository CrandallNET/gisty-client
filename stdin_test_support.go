package main

import (
	"io"
	"os"
)

// osStdin is a small indirection for tests so `gisty put` can read from an
// in-memory source without forking a subprocess.
var osStdin io.Reader = os.Stdin
