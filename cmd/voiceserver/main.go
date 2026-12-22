// Command voiceserver turns a recorded voice memo into a spoken reply
// from Claude Code, inside a chosen repo.
//
//	voiceserver serve  [-config ~/.voice-server/config.json]
//	voiceserver doctor [-config ~/.voice-server/config.json] [-live]
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/wormholecowboy/voice-server-test/internal/config"
	"github.com/wormholecowboy/voice-server-test/internal/doctor"
	"github.com/wormholecowboy/voice-server-test/internal/server"
	"github.com/wormholecowboy/voice-server-test/internal/tts"
)

const usage = `voiceserver turns a voice memo into a spoken reply from Claude Code.

Usage:
  voiceserver serve  [-config PATH]          run the HTTP server
  voiceserver doctor [-config PATH] [-live]  check this machine is ready

The default config is ~/.voice-server/config.json (see config.example.json).
Run both from this repo's checkout, so the Kokoro sidecar in tts/ is found.
`

func main() {
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "serve":
		os.Exit(serve(os.Args[2:]))
	case "doctor":
		os.Exit(runDoctor(os.Args[2:]))
	case "-h", "-help", "--help", "help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", os.Args[1], usage)
		os.Exit(2)
	}
}

func loadConfig(fs *flag.FlagSet, args []string, extra func()) (*config.Config, error) {
	path := fs.String("config", config.DefaultPath, "config file")
	if extra != nil {
		extra()
	}
	fs.Parse(args)
	if fs.NArg() > 0 {
		return nil, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	return config.Load(*path)
}

func runDoctor(args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	var live bool
	cfg, err := loadConfig(fs, args, func() {
		fs.BoolVar(&live, "live", false, "also make one real claude call (uses a little usage)")
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "FAIL  config:", err)
		return 1
	}
	fmt.Println("PASS  config:", cfg.File)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if doctor.Run(ctx, cfg, doctor.Opts{Live: live}) > 0 {
		return 1
	}
	return 0
}

// cleanDaily deletes old reply audio once a day, so a server that stays up
// for weeks still cleans. tmp/ is left alone: a turn may be using it.
func cleanDaily(ctx context.Context, dir string) {
	t := time.NewTicker(24 * time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			if err := server.CleanOldAudio(dir, server.AudioMaxAge, now); err != nil {
				log.Printf("audio cleanup: %v", err)
			}
		}
	}
}

func serve(args []string) int {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	cfg, err := loadConfig(fs, args, nil)
	if err != nil {
		log.Print(err)
		return 1
	}
	if err := server.Prepare(cfg.DataDir); err != nil {
		log.Printf("data dir %s: %v", cfg.DataDir, err)
		return 1
	}
	wd, err := os.Getwd()
	if err != nil {
		log.Print(err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	sidecar := tts.New(tts.Config{UV: cfg.Tools.UV, WorkDir: wd, Model: cfg.Kokoro.Model,
		Voices: cfg.Kokoro.Voices, Voice: cfg.Kokoro.Voice, Speed: cfg.Kokoro.Speed})
	defer sidecar.Close()
	log.Print("starting Kokoro sidecar")
	start := time.Now()
	if err := sidecar.Start(ctx); err != nil {
		log.Printf("%v (run `voiceserver doctor` to check the setup)", err)
		return 1
	}
	log.Printf("Kokoro ready in %.1fs", time.Since(start).Seconds())

	if !server.HasAllowedLogins(cfg.AllowedLogins) {
		log.Print("allowed_logins is empty: only this machine can use the server; requests through Tailscale Serve in HTTP mode are refused until you set it; never use serve --tcp or --tls-terminated-tcp")
	}
	srv := server.New(cfg, sidecar)
	hs := srv.HTTPServer()
	// Bind first, so "listening on" is only logged once it is true, with
	// the real address (a port of 0 gets a free one).
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		log.Print(err)
		return 1
	}
	errc := make(chan error, 1)
	go func() { errc <- hs.Serve(ln) }()
	log.Printf("listening on http://%s (%d repos)", ln.Addr(), len(cfg.Repos))
	go cleanDaily(ctx, filepath.Join(cfg.DataDir, "audio"))

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Print(err)
			return 1
		}
	case <-ctx.Done():
		// Running turns get SIGINT so Claude ends cleanly (10 s grace), and
		// each is logged as a RUN_ERROR. Wait covers stream turns, which run
		// after their handler has answered; then Shutdown ends the requests.
		log.Print("shutting down: stopping running turns")
		srv.Stop()
		// 30 s each, as the plist's ExitTimeOut (75 s) allows: with one
		// shared limit, a slow Wait left Shutdown no time at all.
		wctx, wcancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer wcancel()
		if err := srv.Wait(wctx); err != nil {
			log.Printf("shutdown: turns still running: %v", err)
		}
		sctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := hs.Shutdown(sctx); err != nil {
			log.Printf("shutdown: %v", err)
		}
	}
	return 0
}
