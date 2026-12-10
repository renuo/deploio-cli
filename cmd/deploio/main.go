package main

import (
	"io"
	"os"

	"k8s.io/klog/v2"

	"github.com/renuo/deploio-cli/internal/cli"
)

func main() {
	// client-go logs retries and stream errors itself; they would break our
	// output and the dashboard. Errors still reach us as return values.
	klog.LogToStderr(false)
	klog.SetOutput(io.Discard)
	os.Exit(cli.Execute())
}
