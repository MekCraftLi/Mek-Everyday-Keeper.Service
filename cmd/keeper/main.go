package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/version"
)

func main() {
	asJSON := flag.Bool("json", false, "output as JSON")
	flag.Parse()

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		_ = enc.Encode(map[string]string{
			"service": version.ServiceName,
			"version": version.Version,
		})
		return
	}
	fmt.Printf("keeper CLI v%s\n", version.Version)
}
