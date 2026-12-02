package main

import (
	"fmt"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/version"
)

func main() {
	fmt.Printf("%s v%s\n", version.ServiceName, version.Version)
}
