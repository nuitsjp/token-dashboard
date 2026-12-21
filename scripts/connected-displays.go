// Report only the model names needed by the local Playwright tests.
package main

import (
	"fmt"
	"log"

	"token-monitor-turzx/internal/turzx"
)

func main() {
	devices, err := turzx.List()
	if err != nil {
		log.Fatal(err)
	}
	for _, device := range devices {
		profile, _ := turzx.ProfileForID(device.ID)
		fmt.Println(profile.Model)
	}
}
