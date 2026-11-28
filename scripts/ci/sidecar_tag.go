package main

import (
	"fmt"

	"github.com/rocketbyte/offload-runtime/pkg/mutagen"
	"github.com/rocketbyte/offload-runtime/pkg/sidecar"
)

func main() {
	fmt.Printf("%s:%s\n", sidecar.BaseTag, mutagen.Version)
}
