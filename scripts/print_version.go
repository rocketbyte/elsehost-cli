//go:build ignore

// print_version prints the version defined in pkg/mutagen/version.go. Release
// automation uses it to check that a tag matches the source.
package main

import (
	"fmt"

	"github.com/rocketbyte/offload-runtime/pkg/mutagen"
)

func main() {
	fmt.Println(mutagen.Version)
}
