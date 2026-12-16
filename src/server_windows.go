//go:build windows
// +build windows

package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jpillora/overseer"

	"sersh.com/totaltube/frontend/db"
	"sersh.com/totaltube/frontend/geoip"
	"sersh.com/totaltube/frontend/handlers"
	"sersh.com/totaltube/frontend/helpers"
	"sersh.com/totaltube/frontend/internal"
	"sersh.com/totaltube/frontend/site"
)

func startServer() {
	server(overseer.State{
		GracefulShutdown: make(chan bool),
	})
}
func server(_ overseer.State) {
	log.Println("Initializing database...")
	db.InitDB()
	// Flush rendered-page caches when their schema version changed (e.g. after
	// upgrading from a build with unsigned dynamic markers).
	db.EnsurePageCacheSchemaVersion()
	log.Println("Initializing languages...")
	initLanguages()
	log.Println("Initializing pongo templates...")
	site.InitPongo2()
	log.Println("Initializing backgrounds...")
	handlers.InitBackgrounds()
	log.Println("Initializing minifier...")
	helpers.InitMinifier()
	log.Println("Initializing country groups...")
	initCountryGroups()
	go refreshCountryGroups()
	log.Println("Initializing GeoIP...")
	geoip.InitGeoIP(internal.Config.Database.Path, internal.Config.General.GeoipUrl)
	log.Println("Initializing router...")
	app := InitRouter()
	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", internal.Config.General.Port),
		Handler:           app,
		IdleTimeout:       30 * time.Second,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		log.Println("Running totaltube-frontend on port", internal.Config.General.Port)
		err := srv.ListenAndServe()
		if err != nil {
			fmt.Println(err)
		}
		//fmt.Println(app.Listen(fmt.Sprintf(":%d", internal.Config.General.Port)))
	}()
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt)
	signal.Notify(c, syscall.SIGTERM)
	signal.Notify(c, syscall.SIGABRT)
	signal.Notify(c, syscall.SIGKILL)
	<-c
	// The program is going to finish
	log.Println("Making some cleanup before exit...")
	db.BeforeClose()
	geoip.ExitCleanup()
}

func startChild(_ bool) {
	log.Fatalln("this command is not for windows")
}
