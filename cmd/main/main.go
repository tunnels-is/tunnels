package main

import (
	"embed"
	"flag"
	"fmt"
	"os"

	"github.com/tunnels-is/tunnels/client"
	"github.com/tunnels-is/tunnels/cmd/service"
	"github.com/tunnels-is/tunnels/version"
)

//go:embed wintun.dll
var DLL embed.FS

func main() {
	showVersion := false
	minimalPath := ""
	flag.BoolVar(&showVersion, "version", false, "show version and exit")
	flag.StringVar(&minimalPath, "minimal", "", "connect from a provisioned credentials file")

	s := client.STATE.Load()
	flag.StringVar(&s.BasePath, "basePath", "", "manually set base path for the config and log files")
	flag.StringVar(&s.TunnelType, "tunnelType", "default", "defines which tunnel type should be automatically generate if no default tunnel/tunnels.conf exists. Available types: default, strict, iot")
	flag.BoolVar(&s.Debug, "debug", false, "manually enable debug")
	flag.BoolVar(&s.RequireConfig, "requireConfig", false, "Force tunnels to require disk config to start")
	flag.BoolVar(&s.Pprof, "pprof", false, "enable localhost pprof HTTP server (heap profiles include secrets)")
	flag.StringVar(&s.PprofAddr, "pprofAddr", "127.0.0.1:6060", "pprof listen address (loopback only)")
	flag.Parse()
	client.STATE.Store(s)

	if showVersion {
		fmt.Println(version.Version)
		os.Exit(0)
	}

	client.WintunDLL = DLL
	if minimalPath != "" {
		service.StartCLI(minimalPath)
		return
	}
	service.Start()
}
