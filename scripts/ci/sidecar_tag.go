package main

import (
	"fmt"

	"github.com/rocketbyte/elsehost-cli/pkg/mutagen"
	"github.com/rocketbyte/elsehost-cli/pkg/sidecar"
)

func main() {
	fmt.Printf("%s:%s\n", sidecar.BaseTag, mutagen.Version)
}
