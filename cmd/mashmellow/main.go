// Mashmellow on a computer. The desktop app starts this and shows the address
// it prints. Run by hand, open that address in a browser.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/Jakethesnkae/Mashmellow/internal/app"
)

func main() {
	config, _ := os.UserConfigDir()
	dir := flag.String("data", filepath.Join(config, "Mashmellow"), "folder for the encrypted vaults")
	child := flag.Bool("child", false, "stop when standard input closes")
	flag.Parse()
	name, _ := os.Hostname()
	url, stop, err := app.Start(*dir, name)
	if err != nil {
		log.Fatalf("Mashmellow could not start: %v", err)
	}
	fmt.Println("Mashmellow is at", url)
	ctx, done := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	if *child { // so nothing is left running if the window crashes
		go func() { io.Copy(io.Discard, os.Stdin); done() }()
	}
	<-ctx.Done()
	stop()
}
