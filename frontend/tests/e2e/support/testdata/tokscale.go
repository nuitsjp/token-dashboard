// Stand-in for the external CLI. The desktop and the installed service both
// run this executable, with their actual Windows tokens and collector options.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"golang.org/x/sys/windows"
)

func main() {
	dir := os.Getenv("TOKSCALE_CONFIG_DIR")
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || dir == "" {
		os.Exit(1)
	}
	args := os.Args[1:]
	if user.User.Sid.IsWellKnown(windows.WinLocalSystemSid) {
		home, err := os.ReadFile(filepath.Join(dir, "operator.txt"))
		if err != nil || !slices.Equal(args, []string{"--offline", "--home", string(home), "graph", "--no-spinner"}) {
			os.WriteFile(filepath.Join(dir, "unexpected-system-command"), nil, 0600)
			os.Exit(1)
		}
		args = args[3:]
	} else if len(args) > 1 && args[0] == "--offline" {
		args = args[1:]
	}
	switch args[0] {
	case "graph", "usage":
		data, err := os.ReadFile(filepath.Join(dir, args[0]+".json"))
		if err != nil {
			os.Exit(1)
		}
		os.Stdout.Write(data)
	case "antigravity":
		fmt.Println(`{"detectedConnections":0}`)
	case "cursor":
		fmt.Println(`{"synced":false,"error":"Not authenticated"}`)
	default:
		os.Exit(1)
	}
}
