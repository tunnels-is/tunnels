package service

import (
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"time"

	"github.com/tunnels-is/tunnels/client"
)

// Start ...
func Start() {
	defer func() {
		if r := recover(); r != nil {
			fmt.Println(r, string(debug.Stack()))
		}
	}()

	runtime.GOMAXPROCS(runtime.NumCPU())
	err := client.InitService()
	if err != nil {
		time.Sleep(5 * time.Second)
		fmt.Println("Unable to initialize tunnels:", err)
		os.Exit(1)
	}
	if err := client.ActivateAccountIfNone(); err != nil {
		fmt.Println("Unable to activate account:", err)
	}
	client.LaunchTunnels()
}

// StartCLI connects from a provisioned credentials file.
func StartCLI(credentialsPath string) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Println(r, string(debug.Stack()))
		}
	}()

	runtime.GOMAXPROCS(runtime.NumCPU())
	if err := client.StartMinimal(credentialsPath); err != nil {
		fmt.Println("Unable to start tunnels:", err)
		os.Exit(1)
	}
}
