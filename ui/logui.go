package ui

import (
	"fmt"
	"os"
	"time"
)

const uiDiagLog = "/tmp/tunnels-ui.log"

func logUI(format string, args ...any) {
	f, err := os.OpenFile(uiDiagLog, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o666)
	if err != nil {
		return
	}
	_ = os.Chmod(uiDiagLog, 0o666)
	defer f.Close()
	msg := fmt.Sprintf(format, args...)
	fmt.Fprintf(f, "%s %s\n", time.Now().Format(time.RFC3339Nano), msg)
	fmt.Fprintln(os.Stderr, msg)
}
