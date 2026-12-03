package client

import (
	"crypto/md5"
	"fmt"
	"log"
	"runtime"
	"strings"
	"time"

	wgdevice "golang.zx2c4.com/wireguard/device"
)

func checkLogUniqueness(log *string) (shouldLog bool) {
	hash := md5.Sum([]byte(*log))
	hashStr := string(hash[:])
	_, exists := logRecordHash.Load(hashStr)
	if !exists {
		logRecordHash.Store(hashStr, true)
		return true
	}
	return false
}

// CleanUniqueLogMap ...
func CleanUniqueLogMap() {
	defer func() {
		time.Sleep(10 * time.Second)
	}()
	defer RecoverAndLog()
	logRecordHash.Clear()
}

func callerName(skip int) string {
	pc := make([]uintptr, 10)
	runtime.Callers(skip, pc)
	f := runtime.FuncForPC(pc[0])
	name := f.Name()
	sn := strings.Split(name, ".")
	if sn[len(sn)-1] == "func1" {
		return sn[len(sn)-2]
	}
	return sn[len(sn)-1]
}

// DEBUG ...
func DEBUG(Line ...any) {
	conf := CONFIG.Load()
	state := STATE.Load()
	if !state.Debug {
		if !conf.DebugLogging {
			return
		}
	}

	x := ""
	for _, v := range Line {
		x += fmt.Sprintf("%v ", v)
	}

	select {
	case LogQueue <- fmt.Sprintf(
		"%s || DEBUG || %s || %s",
		time.Now().Format("01-02 15:04:05"),
		callerName(3),
		fmt.Sprint(x),
	):
	default:
		logDirect(false, "COULD NOT PLACE LOG IN THE LOG QUEUE")
	}
}

// ERROR ...
func ERROR(Line ...any) {
	conf := CONFIG.Load()
	state := STATE.Load()
	if !state.Debug && !conf.DebugLogging && !conf.ErrorLogging {
		return
	}

	x := ""
	for _, v := range Line {
		x += fmt.Sprintf("%v ", v)
	}
	checkLogUniqueness(&x)

	select {
	case LogQueue <- fmt.Sprintf(
		"%s || ERROR || %s || %s",
		time.Now().Format("01-02 15:04:05"),
		callerName(3),
		fmt.Sprint(x),
	):
	default:
		logDirect(false, "COULD NOT PLACE LOG IN THE LOG QUEUE")
	}
}

// SECURITY ...
func SECURITY(Line ...any) {
	x := ""
	for _, v := range Line {
		x += fmt.Sprintf("%v ", v)
	}
	msg := fmt.Sprintf("%s || SECURITY || %s || %s",
		time.Now().Format("01-02 15:04:05"), callerName(3), x)
	log.Println(msg)
	select {
	case LogQueue <- msg:
	default:
	}
}

// INFO ...
func INFO(Line ...any) {
	conf := CONFIG.Load()
	state := STATE.Load()
	if !state.Debug && !conf.DebugLogging && !conf.InfoLogging {
		return
	}

	x := ""
	for _, v := range Line {
		x += fmt.Sprintf("%v", v)
	}

	select {
	case LogQueue <- fmt.Sprintf(
		"%s || INFO  || %s || %s",
		time.Now().Format("01-02 15:04:05"),
		callerName(3),
		fmt.Sprint(x),
	):
	default:
		logDirect(false, "COULD NOT PLACE LOG IN THE LOG QUEUE")
	}
}

// ROUTINE ...
func ROUTINE(Line ...any) {
	conf := CONFIG.Load()
	state := STATE.Load()
	if !state.Debug {
		if !conf.DebugLogging {
			return
		}
	}

	x := ""
	for _, v := range Line {
		x += fmt.Sprintf("%v ", v)
	}

	select {
	case LogQueue <- fmt.Sprintf(
		"%s || ROUTINE || %s || %s",
		time.Now().Format("01-02 15:04:05"),
		callerName(3),
		fmt.Sprint(x),
	):
	default:
		logDirect(false, "COULD NOT PLACE LOG IN THE LOG QUEUE")
	}
}

// StartLogQueueProcessor ...
func StartLogQueueProcessor() {
	defer RecoverAndLog()
	DEBUG("Starting the log processor")

	var line string
	for {
		line = <-LogQueue
		conf := CONFIG.Load()
		state := STATE.Load()
		if conf.ConsoleLogging || state.Debug {
			fmt.Println(line)
		}

		if conf.ConsoleLogOnly {
			continue
		}

		PollLogMu.Lock()
		if PollLogBuf == nil {
			PollLogBuf = make([]string, 0, 5000)
		}
		if len(PollLogBuf) >= 5000 {
			copy(PollLogBuf, PollLogBuf[1:])
			PollLogBuf[4999] = line
			PollLogBuf = PollLogBuf[:5000]
		} else {
			PollLogBuf = append(PollLogBuf, line)
		}
		PollLogMu.Unlock()
		emitUILog(line)

		if LogFile != nil {
			_, err := LogFile.WriteString(line + "\n")
			if err != nil {
				logDirect(err)
			}
		}
	}
}

func logDirect(err any, msgs ...any) {
	log.Println(tagError+" || ", fmt.Sprint(msgs...), " >> system error: ", err)
}

var wgInfoPatterns = []string{
	"Interface up requested",
	"Interface down requested",
	"Interface state was",
	"Device closing",
	"Device closed",
	"MTU updated",
	"UDP bind has been updated",
	"- Starting",
	"- Stopping",
	"Handshake did not complete after %d attempts, giving up",
	"Removing all keys, since we haven't received a new one",
	"Retrying handshake because we stopped hearing back",
}

func isWGInfoFormat(format string) bool {
	for _, p := range wgInfoPatterns {
		if strings.Contains(format, p) {
			return true
		}
	}
	return false
}

func wgLog(level, format string, args ...any) {
	conf := CONFIG.Load()
	state := STATE.Load()
	if !state.Debug && !conf.DebugLogging {
		return
	}

	msg := fmt.Sprintf(format, args...)
	select {
	case LogQueue <- fmt.Sprintf(
		"%s || %s || wg-client || %s",
		time.Now().Format("01-02 15:04:05"),
		level,
		msg,
	):
	default:
		logDirect(false, "COULD NOT PLACE LOG IN THE LOG QUEUE")
	}
}

// NewWGLogger ...
func NewWGLogger() *wgdevice.Logger {
	return &wgdevice.Logger{
		Verbosef: func(format string, args ...any) {
			if isWGInfoFormat(format) {
				wgLog("INFO ", format, args...)
			} else {
				wgLog("DEBUG", format, args...)
			}
		},
		Errorf: func(format string, args ...any) {
			wgLog("ERROR", format, args...)
		},
	}
}
