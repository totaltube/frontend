package main

import (
	"fmt"
	"log"
	"os"
	"runtime"

	"github.com/alecthomas/kong"
	"github.com/pkg/errors"
	"github.com/posener/complete"
	"github.com/willabides/kongplete"

	"sersh.com/totaltube/frontend/api"
	"sersh.com/totaltube/frontend/internal"
)

var version = "dev"

func main() {
	if runtime.GOOS == "windows" {
		log.SetFlags(log.Lshortfile | log.LstdFlags)
	} else {
		log.SetFlags(log.Lshortfile)
	}
	internal.Version = version
	parser := kong.Must(&CLI,
		kong.Name("totaltube"),
		kong.Description("Total tube version "+version),
		kong.UsageOnError(),
	)
	kongplete.Complete(parser,
		kongplete.WithPredictor("toml", complete.PredictFiles("*.toml")),
	)
	ctx, err := parser.Parse(os.Args[1:])
	parser.FatalIfErrorf(err)
	switch ctx.Command() {
	case "start":
		log.Println("Initializing configuration...")
		internal.InitConfig(CLI.Config)
		log.Println("Initializing minion options...")
		internal.Config.Options, err = api.Options(nil)
		if err != nil {
			panic(errors.Wrap(err, "Can't get sites options"))
		}
		log.Println("Starting server...")
		startServer()
	case "child":
		log.Println("Initializing configuration...")
		internal.InitConfig(CLI.Config)
		log.Println("Initializing minion options...")
		internal.Config.Options, err = api.Options(nil)
		if err != nil {
			panic(errors.Wrap(err, "Can't get sites options"))
		}
		startChild(true)
	case "install":
		Install()
	case "backup":
		Backup()
	case "translate":
		internal.InitConfig(CLI.Config)
		RunTranslateCommand(CLI.Translate.Domains, CLI.Translate.Langs, CLI.Translate.Force)
	case "cleanup-sites":
		internal.InitConfig(CLI.Config)
		RunCleanupSitesCommand(CLI.CleanupSites.Apply)
	default:
		fmt.Println("unknown command")
	}
}
