package client

import (
	"fmt"
	"os"
	"time"
)

const diagLogPath = "/tmp/tunnels-ui.log"

func diag(msg string) {
	f, err := os.OpenFile(diagLogPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o666)
	if err != nil {
		return
	}
	_ = os.Chmod(diagLogPath, 0o666)
	fmt.Fprintf(f, "%s client %s\n", time.Now().Format(time.RFC3339Nano), msg)
	_ = f.Close()
}
