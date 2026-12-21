package waitfile

import (
	"flag"
	"fmt"
	"os"
	"time"

	handshake "github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/rendezvous"
)

func Run(args []string) int {
	fs := flag.NewFlagSet("wait", flag.ContinueOnError)
	waitFile := fs.String("wait-file", "", "file to wait for")
	timeoutMs := fs.Int("timeout-ms", 5000, "timeout in milliseconds")
	rendezvous := fs.String("rendezvous", "", "rendezvous file path")
	exitReceipt := fs.String("exit-receipt", "", "last successful child exit receipt")

	if pErr := fs.Parse(args); pErr != nil {
		return 2
	}
	if *waitFile == "" || *timeoutMs <= 0 {
		return 2
	}
	if err := handshake.Signal(*rendezvous, "waiting"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if wErr := handshake.WaitForFile(*waitFile, time.Duration(*timeoutMs)*time.Millisecond); wErr != nil {
		fmt.Fprintf(os.Stderr, "wait error: %v\n", wErr)
		return 1
	}
	if err := handshake.Signal(*exitReceipt, "wait-exited-0"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}
