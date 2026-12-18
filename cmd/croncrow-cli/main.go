// Command croncrow-cli is Croncrow's command-line client on its own: the
// same commands as "croncrow jobs", "croncrow config apply"... of the
// server binary, for machines that do not run the server.
package main

import (
	"os"

	"github.com/achedon12/croncrow/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:], ""))
}
