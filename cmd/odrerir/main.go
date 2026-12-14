// Command odrerir runs the Odrerir server and its maintenance tasks.
package main

import (
	"fmt"
	"os"
)

const usage = `usage: odrerir <command>

commands:
  serve          run the web server (default)
  migrate        apply database migrations and set up the server's database role
  init-secrets   create passwords, keys and certificates for a new install
  healthcheck    exit 0 if the local server answers (for container health checks)
`

func main() {
	cmd, args := "serve", []string{}
	if len(os.Args) > 1 {
		cmd, args = os.Args[1], os.Args[2:]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve()
	case "migrate":
		err = migrate()
	case "init-secrets":
		err = initSecrets(args)
	case "healthcheck":
		err = healthcheck()
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "odrerir:", err)
		os.Exit(1)
	}
}
