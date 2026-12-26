package cli_test

import (
	"os"

	"github.com/ArmornetIO/ota/cli"
	"github.com/ArmornetIO/ota/client"
)

// Your binary, with `update`, `run` and `offer` beside its own commands.
func ExampleCommands() {
	if len(os.Args) > 1 {
		if run, ok := cli.Commands(loadConfig)[os.Args[1]]; ok {
			os.Exit(run(os.Args[2:]))
		}
	}

	// serve()
}

// loadConfig runs only when an ota command does, so the rest of the program
// never pays for it.
func loadConfig() (cli.Config, error) {
	return cli.Config{
		Client: []client.Option{
			client.WithProgram("myapp"),
			client.WithTransport(&client.HTTPTransport{BaseURL: "https://updates.example.com"}),
			// …the same options the program's own updater uses.
		},
	}, nil
}
