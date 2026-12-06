package main

import (
	"embed"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"

	"wa-desktop/internal/desktop"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed internal/desktop/tray_icon.png
var appIconPNG []byte

func hasMinimizedFlag(args []string) bool {
	for _, arg := range args {
		switch strings.ToLower(strings.TrimSpace(arg)) {
		case "--minimized", "-minimized", "--hidden":
			return true
		}
	}
	return false
}

func main() {
	var prefsStore *desktop.PrefsStore
	if dataDir, err := desktop.DataDir(); err != nil {
		log.Printf("main: resolve data dir: %v", err)
	} else {
		ps, err := desktop.LoadPrefsStore(filepath.Join(dataDir, "config.json"))
		if err != nil {
			log.Printf("main: load prefs (using defaults): %v", err)
		}
		prefsStore = ps
	}

	prefs := desktop.DefaultPrefs()
	if prefsStore != nil {
		prefs = prefsStore.Get()
	}

	startHidden := prefs.StartMinimized || hasMinimizedFlag(os.Args[1:])
	startState := options.Normal
	if prefs.WindowMaximised && !startHidden {
		startState = options.Maximised
	}

	winTheme := windows.Dark
	if prefs.Theme == "light" || prefs.Theme == "claude-light" {
		winTheme = windows.Light
	}

	app := NewApp(prefsStore, appIconPNG, startHidden)

	err := wails.Run(&options.App{
		Title:            "wa-desktop",
		Width:            prefs.WindowWidth,
		Height:           prefs.WindowHeight,
		MinWidth:         desktop.MinWindowWidth,
		MinHeight:        desktop.MinWindowHeight,
		Frameless:        true,
		StartHidden:      startHidden,
		WindowStartState: startState,
		CSSDragProperty:  "--wails-draggable",
		CSSDragValue:     "drag",
		BackgroundColour: &options.RGBA{R: 17, G: 27, B: 33, A: 255},
		AssetServer: &assetserver.Options{
			Assets: assets,
			Middleware: func(next http.Handler) http.Handler {
				media := app.mediaHandler()
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if strings.HasPrefix(r.URL.Path, "/media/") {
						media.ServeHTTP(w, r)
						return
					}
					next.ServeHTTP(w, r)
				})
			},
		},
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId:               "wa-desktop-single-instance-7c9f2a10",
			OnSecondInstanceLaunch: app.onSecondInstance,
		},
		OnStartup:     app.startup,
		OnDomReady:    app.domReady,
		OnBeforeClose: app.beforeClose,
		OnShutdown:    app.shutdown,
		Bind: []interface{}{
			app,
		},
		Windows: &windows.Options{
			Theme: winTheme,
		},
	})
	if err != nil {
		log.Fatalf("wails run failed: %v", err)
	}
}
