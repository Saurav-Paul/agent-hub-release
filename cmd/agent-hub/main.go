// Command agent-hub serves the knowledge base and the MCP gateway, and
// manages the gateway's list of downstream servers.
//
//	agent-hub [serve] [--addr ADDR] [--db PATH]
//	agent-hub mcp add <name> --url URL [--header K=V]... [--description TEXT]
//	agent-hub mcp add <name> [--env K=V]... [--description TEXT] -- <command> [args...]
//	agent-hub phone setup|status|off [--json] [--port 7788]
//	agent-hub preview check|start|list|stop [--json] [--port 7788]
//	agent-hub mcp stdio
//	agent-hub mcp add claude-desktop
//	agent-hub mcp list
//	agent-hub mcp remove <name>
//	agent-hub import    (skills and agents installed in Claude Code or Codex)
package main

import (
	"agent-hub/internal/termhost"
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agent-hub/internal/activity"
	"agent-hub/internal/api"
	"agent-hub/internal/events"
	"agent-hub/internal/gateway"
	"agent-hub/internal/kb"
	"agent-hub/internal/library"
	"agent-hub/internal/llm"
	"agent-hub/internal/mcpserver"
	"agent-hub/internal/memory"
	"agent-hub/internal/phone"
	"agent-hub/internal/projects"
	"agent-hub/internal/push"
	"agent-hub/internal/rooms"
	"agent-hub/internal/scope"
	"agent-hub/internal/sessions"
	"agent-hub/internal/settings"
	"agent-hub/internal/storage"
	"agent-hub/internal/sysinfo"
	"agent-hub/internal/vault"
)

func main() {
	args := os.Args[1:]
	cmd := "serve"
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		cmd, args = args[0], args[1:]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve(args)
	case "phone":
		err = phone.Command(args, os.Stdout)
	case "preview":
		err = phone.PreviewCommand(args, os.Stdout)
	case "mcp":
		err = mcpCmd(args)
	case "import":
		err = importCmd(args)
	case "room":
		err = roomCmd(args)
	case "builtins":
		err = builtinsCmd(args)
	case "key":
		err = keyCmd(args)
	case "version":
		fmt.Println(buildVersion())
	default:
		err = fmt.Errorf("unknown command %q (serve, mcp, import, room, builtins, key, phone, preview, version)", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "agent-hub:", err)
		os.Exit(1)
	}
}

func openDB(path string) (*sql.DB, error) {
	db, err := storage.Open(path, kb.Schema, kb.ImagesSchema, gateway.Schema, library.Schema, settings.Schema, vault.Schema, activity.Schema, scope.Schema, memory.Schema, sessions.Schema, rooms.Schema, projects.Schema, termhost.Schema, api.DeviceSchema, push.Schema)
	if err != nil {
		return nil, err
	}
	if err := errors.Join(kb.Migrate(db), kb.MigrateLinks(db), gateway.Migrate(db), library.Migrate(db), vault.Migrate(db), activity.Migrate(db), memory.Migrate(db), sessions.Migrate(db), rooms.Migrate(db), rooms.MigrateSearch(db), projects.Migrate(db)); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func serve(args []string) error {
	started := time.Now()
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:7788", "listen address; keep it on localhost until there is auth")
	dbPath := fs.String("db", storage.DefaultPath(), "SQLite database file")
	webDir := fs.String("web", "web/dist", "built web interface to serve; empty to serve none")
	notifyOn := fs.Bool("notify", true, "send macOS notifications and Web Push (disable for a test copy)")
	standIns := fs.Bool("stand-in-agents", false, "for a test copy: hosted terminals run cat in place of Claude Code or Codex")
	fs.Parse(args)
	// Settle the address and key before anything else runs, so a bad
	// address cannot leave the agents pointed at a server that never starts.
	if err := remoteAddrError(*addr); err != nil {
		return err
	}
	// The key is always on: requests from other machines, including those a
	// local proxy such as Tailscale in userspace mode relays to loopback,
	// need it. Requests from this machine itself never do.
	k, err := accessKey(*dbPath)
	if err != nil {
		return fmt.Errorf("the access key: %w", err)
	}
	keys := newAccessKeys(k)
	acc := api.Access{Addr: *addr, Current: keys.current}
	if !isLoopback(*addr) {
		log.Printf("serving beyond this machine on %s: other machines need the key from `agent-hub key`", *addr)
	}

	db, err := openDB(*dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	bus := events.NewBus()
	store := kb.New(db, bus)
	gw := gateway.New(gateway.NewRegistry(db, bus))
	// The key sits beside the database, readable only by this user.
	vlt := vault.New(db, bus, filepath.Join(filepath.Dir(*dbPath), "vault.key"))
	gw.Secrets = vlt.Expand
	logs := activity.New(db, bus)
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	lib := library.New(db, bus, home)
	scopes := scope.New(db, bus, home)
	lib.Scopes = scopes
	// The skills and role agents agent-hub's own features need ship with
	// it. After Scopes: an update reinstalls into the folders an item is
	// limited to.
	// So is its guide, a note every install can answer from.
	if res, err := store.EnsureBuiltins(context.Background()); err != nil {
		log.Printf("kb: built-in notes: %v", err)
	} else if len(res.Added)+len(res.Updated) > 0 {
		log.Printf("kb: built-in notes added %v, updated %v", res.Added, res.Updated)
	}
	if res, err := lib.EnsureBuiltins(context.Background()); err != nil {
		log.Printf("library: built-ins: %v", err)
	} else {
		if len(res.Added)+len(res.Updated) > 0 {
			log.Printf("library: built-ins added %v, updated %v", res.Added, res.Updated)
		}
		if len(res.Edited) > 0 {
			log.Printf("library: built-ins kept as you edited them (they differ from this build's): %v", res.Edited)
		}
	}
	mem := memory.New(db, bus, home, scopes)
	scopes.Check = func(ctx context.Context, kind, name string) error {
		if kind == memory.Kind {
			_, err := mem.Get(ctx, name)
			return err
		}
		if kind == "server" {
			_, err := gw.Registry().Get(ctx, name)
			return err
		}
		_, err := lib.Get(ctx, library.Kind(kind), name)
		return err
	}
	scopes.Apply = func(ctx context.Context, kind, name string) error {
		if kind == "server" || kind == memory.Kind {
			return nil // checked on each use
		}
		return lib.ApplyScope(ctx, library.Kind(kind), name)
	}
	prefs := settings.New(db, bus, home)
	// agent-hub's own model work runs on the user's Claude Code, headless.
	model := llm.Claude(filepath.Join(filepath.Dir(*dbPath), "llm"))
	sess := sessions.New(db, bus, mem, store, model, home)
	rms := rooms.New(db, bus)
	rms.Waker = rooms.Herdr{}
	rms.Panes = rooms.Herdr{}
	rms.TrustWatch = 2 * time.Minute
	rms.PaneCwds = rooms.HerdrCwds
	rms.Roles = libraryRoles{lib}
	self, _ := os.Executable()
	rms.Chat = func(room string) []string {
		return []string{self, "room", "--addr", *addr, room}
	}
	prj := projects.New(db, bus)
	sess.Projects = prj
	// A finished task may have taught something: offer a note draft.
	prj.OnDone = func(t projects.Task) { sess.QueueTaskNote(rms, t) }
	// A room that ends sends its board task to review, with its last word.
	rms.OnArchived = func(room string) {
		ctx := context.Background()
		if err := prj.RoomEnded(ctx, room, rms.LastWord(ctx, room)); err != nil {
			log.Printf("projects: room %s ended: %v", room, err)
		}
	}
	pairing := &mcpserver.Pairing{Rooms: rms, Chat: rms.Chat, Projects: prj}
	// Bring installed copies and the agents' settings in line with this build.
	go func() {
		lib.Refresh(context.Background())
		// A new install adds itself to Claude Code and Codex, once each. It
		// runs before Sync, which creates the agents' folders for hooks:
		// only an agent whose folder was already there is installed.
		for _, c := range prefs.Connect(context.Background(), "http://"+localAddr(*addr)+"/mcp") {
			switch c.Result {
			case "added":
				log.Printf("connected %s to agent-hub; restart it to use agent-hub", c.Agent)
			case "failed":
				log.Printf("could not connect %s to agent-hub: %s", c.Agent, c.Detail)
			}
		}
		ensureSessionHooks(context.Background(), prefs, localAddr(*addr))
		prefs.Sync(context.Background())
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	go rms.Watch(ctx, 3*time.Second)
	ask := rms.EnableAssistant(filepath.Join(filepath.Dir(*dbPath), "ask"), prefs, model)
	runner := rooms.NewRunner(rms)
	go ask.Watch(ctx)
	runner.MCP = "http://" + *addr + "/mcp/headless"
	go runner.Run(ctx, 2*time.Second)
	// Pinned room summaries, after every 60 new messages.
	go sess.WatchRoomSummaries(ctx, rms)
	// Agents in terminals agent-hub hosts. Another core (a test one, on
	// another port) gets a tmux server of its own, so it never sees these.
	socket := "agent-hub"
	if _, port, _ := net.SplitHostPort(*addr); port != "7788" {
		socket += "-" + port
	}
	terms, err := termhost.New(db, bus, socket, filepath.Dir(*dbPath))
	if err != nil {
		log.Fatalf("terminal host: %v", err)
	}
	if *standIns {
		terms.Program = func(string) string { return "/bin/cat" }
	}
	go terms.Watch(ctx, 2*time.Second)
	// Scheduled rooms start on their timetable; one that ends itself gets
	// its note drafted.
	go (&rooms.Scheduler{Store: rms, OnEnd: func(room string) {
		if !sess.QueueRoomNote(rms, room) {
			rms.NotifyRoomDraft(room, false)
		}
	}}).Run(ctx, 30*time.Second)
	defer stop()
	gwDone := make(chan struct{})
	go func() { gw.Run(ctx); close(gwDone) }()
	go logs.Changes(ctx)
	go mem.WatchClaude(ctx, 30*time.Second)
	go sess.Run(ctx)
	go sess.Backfill(ctx)
	go mem.WatchConflicts(ctx, model, 30*24*time.Hour)
	logs.BeforePrune = sess.KeepActivityUsage
	go func() {
		for {
			if n, err := logs.Prune(ctx); err != nil || n > 0 {
				log.Printf("activity: pruned %d old entries (err %v)", n, err)
			}
			if err := sess.Prune(ctx); err != nil {
				log.Printf("usage: prune: %v", err)
			}
			if n, err := store.PruneImages(ctx); err != nil || n > 0 {
				log.Printf("images: pruned %d unused images (err %v)", n, err)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(24 * time.Hour):
			}
		}
	}()
	// A changed secret restarts the servers using it on their next call.
	vaultEvents, unsubscribe := bus.Subscribe()
	defer unsubscribe()
	go func() {
		for e := range vaultEvents {
			if e.Type == "vault.saved" || e.Type == "vault.removed" {
				gw.CloseUsing(e.Key)
			}
		}
	}()

	hub := &api.API{Store: store, Library: lib, Settings: prefs, Vault: vlt, Activity: logs, Scopes: scopes, Memory: mem, Sessions: sess, Rooms: rms, Terminals: terms, Projects: prj, LLM: model, Gateway: gw, Bus: bus, DisableNative: !*notifyOn}
	hub.Push, err = push.New(db, keys.current)
	if err != nil {
		return fmt.Errorf("initialize Web Push: %w", err)
	}
	pairing.Notify = hub.SendNotification
	mux := http.NewServeMux()
	mux.Handle("/mcp", mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		return mcpserver.New(r.Context(), store, lib, gw, vlt, logs, scopes, mem, pairing, sess, r.Header.Get("X-Agent-Hub-Cwd"), r.Header.Get("User-Agent"))
	}, nil))
	// Headless room members reach agent-hub here: the room tools, skills
	// and reading knowledge only.
	headless := *pairing
	headless.Headless = true
	mux.Handle("/mcp/headless", mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		turn := headless
		turn.Room, turn.Member = r.URL.Query().Get("room"), r.URL.Query().Get("member")
		srv := mcpserver.New(r.Context(), store, lib, gw, vlt, logs, scopes, mem, &turn, sess, r.Header.Get("X-Agent-Hub-Cwd"), r.Header.Get("User-Agent"))
		if turn.Room == rooms.AssistantID && turn.Member == rooms.AssistantName {
			return mcpserver.AssistantTools(srv, rms)
		}
		return mcpserver.OnlyTools(srv, rooms.HeadlessTools)
	}, nil))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok\n"))
	})
	monitor := sysinfo.New(ctx, db, *dbPath, buildVersion(), started, terms, *addr)
	monitor.VPN = hub.VPNName
	hub.System = monitor.Get
	hub.Maintenance = &api.Maintenance{DB: db, Path: *dbPath}
	acc.Seen = hub.Maintenance.RecordDevice
	// Previews share dev apps on the tailnet; a test copy (-notify=false)
	// never touches Tailscale.
	if *notifyOn {
		if _, port, err := net.SplitHostPort(*addr); err == nil {
			corePort, _ := strconv.Atoi(port)
			hub.Previews = phone.NewPreviews(filepath.Join(filepath.Dir(*dbPath), "previews.json"), corePort)
			go func() {
				rctx, done := context.WithTimeout(ctx, time.Minute)
				defer done()
				if err := hub.Previews.Recover(rctx); err != nil {
					log.Printf("previews left by the last run: %v", err)
				}
			}()
		}
	}
	hub.Register(mux)
	// The morning digest and the weekly cleanup list, as notifications.
	// Notifications go to the desktop app while it listens, which opens the
	// room when one is clicked; otherwise they are shown with osascript.
	notify := hub.Notify
	if *notifyOn {
		hub.Fallback = rooms.MacNotify
	}
	go rms.NotifyManager(ctx, bus, hub.NotifyRoom)
	go hub.Reminders(ctx, notify, time.Minute)
	go hub.WatchAlerts(ctx, monitor.Snapshot, notify)
	go hub.TicketSync(ctx, time.Hour)
	if *webDir != "" {
		mux.Handle("/", api.Static(*webDir))
	}

	accessHandlers(mux, *addr, *dbPath, keys)
	// Beyond loopback, other machines need the key; this one never does.
	srv := &http.Server{Addr: *addr, Handler: api.GuardWith(acc, mux), ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	go func() {
		log.Printf("agent-hub listening on http://%s/mcp (db %s)", *addr, *dbPath)
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
	}
	if hub.Previews != nil {
		closing, done := context.WithTimeout(context.Background(), 20*time.Second)
		hub.Previews.Close(closing)
		done()
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv.Shutdown(shutdown)
	runner.Wait(6 * time.Second) // headless turns end and are marked to run again
	<-gwDone                     // downstream processes are closed before exit
	return nil
}

func mcpCmd(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: agent-hub mcp stdio|add|list|remove")
	}
	sub, args := args[0], args[1:]
	if sub == "stdio" {
		if len(args) != 0 {
			return errors.New("usage: agent-hub mcp stdio (local core only)")
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return bridgeStdio(ctx, &mcp.StdioTransport{}, 7788)
	}
	if sub == "add" && len(args) == 1 && args[0] == "claude-desktop" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		c := settings.New(nil, nil, home).ConnectDesktop()
		if c.Result != "present" && c.Result != "added" {
			return errors.New(c.Detail)
		}
		fmt.Println(c.Detail)
		return nil
	}

	fs := flag.NewFlagSet("mcp "+sub, flag.ExitOnError)
	dbPath := fs.String("db", storage.DefaultPath(), "SQLite database file")
	var url, desc string
	env, headers := kvFlag{}, kvFlag{}
	if sub == "add" {
		fs.StringVar(&url, "url", "", "URL of an HTTP MCP server")
		fs.StringVar(&desc, "description", "", "what the server is for; shown to agents")
		fs.Var(env, "env", "K=V environment variable for a stdio server (repeatable)")
		fs.Var(headers, "header", "K=V header for an HTTP server (repeatable)")
	}
	// The name comes before the flags: agent-hub mcp add <name> --url ...
	var name string
	if (sub == "add" || sub == "remove") && len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		name, args = args[0], args[1:]
	}
	fs.Parse(args)

	db, err := openDB(*dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	reg := gateway.NewRegistry(db, nil)
	ctx := context.Background()

	switch sub {
	case "add":
		if name == "" {
			return errors.New("usage: agent-hub mcp add <name> (--url URL | -- command args...)")
		}
		s := gateway.Server{Name: name, Description: desc, Env: env, Headers: headers, Enabled: true}
		if url != "" {
			s.Transport, s.URL = "http", url
		} else if rest := fs.Args(); len(rest) > 0 {
			s.Transport, s.Command, s.Args = "stdio", rest[0], rest[1:]
		} else {
			return errors.New("give --url for an HTTP server, or -- command args... for a stdio one")
		}
		if err := reg.Put(ctx, s); err != nil {
			return err
		}
		fmt.Printf("saved %s (%s)\n", name, s.Transport)
	case "list":
		servers, err := reg.List(ctx)
		if err != nil {
			return err
		}
		for _, s := range servers {
			target := s.URL
			if s.Transport == "stdio" {
				target = s.Command
				for _, a := range s.Args {
					target += " " + a
				}
			}
			fmt.Printf("%-20s %-6s %s\n", s.Name, s.Transport, target)
		}
	case "remove":
		if name == "" {
			return errors.New("usage: agent-hub mcp remove <name>")
		}
		if err := reg.Remove(ctx, name); err != nil {
			return err
		}
		fmt.Printf("removed %s\n", name)
	default:
		return fmt.Errorf("unknown mcp command %q (stdio, add, list, remove)", sub)
	}
	return nil
}

// kvFlag collects repeated K=V flags.
type kvFlag map[string]string

func (f kvFlag) String() string { return "" }

func (f kvFlag) Set(v string) error {
	for i := 0; i < len(v); i++ {
		if v[i] == '=' {
			f[v[:i]] = v[i+1:]
			return nil
		}
	}
	return fmt.Errorf("%q: want K=V", v)
}

// builtinsCmd copies this library's current version of the shipped
// skills and roles into the repo's built-in folder, for the next build to
// carry. Run it from the agent-hub repo before a release; -check only says
// what differs.
func builtinsCmd(args []string) error {
	fs := flag.NewFlagSet("builtins", flag.ExitOnError)
	dbPath := fs.String("db", storage.DefaultPath(), "SQLite database file")
	dir := fs.String("dir", filepath.Join("internal", "library", "builtin"), "the built-in folder in the agent-hub repo")
	check := fs.Bool("check", false, "only report what differs; exit 1 if anything does")
	var add multiFlag
	fs.Var(&add, "add", "also ship this library item from now on, as kind/name (e.g. skill/deploy); repeatable")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "usage: agent-hub builtins [-check] [-add kind/name] [-dir path] [-db path]")
		fmt.Fprintln(fs.Output(), "Copies your library's versions of the skills and roles agent-hub ships into the repo, so the next build carries them.")
		fs.PrintDefaults()
	}
	fs.Parse(args)
	// flag stops at the first stray word, so a flag after it would be
	// silently ignored: -check among them would turn a check into a write.
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected %q: builtins takes flags only (put every flag before any other word)", fs.Arg(0))
	}
	// Read only: a check must not change the database, and a mistyped
	// -db must fail rather than create an empty one and report success.
	db, err := storage.OpenReadOnly(*dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	res, err := library.New(db, nil, home).SyncBuiltins(context.Background(), *dir, add, !*check)
	if err != nil {
		return err
	}
	verb := "updated"
	if *check {
		verb = "differs"
	}
	for _, x := range res.Changed {
		fmt.Println(verb, x)
	}
	for _, x := range res.Same {
		fmt.Println("same", x)
	}
	for _, x := range res.Missing {
		fmt.Println("not in your library, shipped copy kept:", x)
	}
	for _, x := range res.Skipped {
		fmt.Println("skipped", x)
	}
	if *check && len(res.Changed) > 0 {
		return fmt.Errorf("%d built-in(s) differ from your library; run agent-hub builtins to copy them", len(res.Changed))
	}
	if !*check && len(res.Changed) > 0 {
		fmt.Println("Review with git diff, then commit and deploy.")
	}
	return nil
}

// multiFlag is a repeatable string flag.
type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

// importCmd adds the skills and agents already installed in Claude Code and
// Codex. With the service running, the web interface's import does the same.
func importCmd(args []string) error {
	fs := flag.NewFlagSet("import", flag.ExitOnError)
	dbPath := fs.String("db", storage.DefaultPath(), "SQLite database file")
	fs.Parse(args)
	db, err := openDB(*dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	res, err := library.New(db, nil, home).Import(context.Background())
	if err != nil {
		return err
	}
	for _, x := range res.Imported {
		fmt.Println("imported", x)
	}
	for _, x := range res.Skipped {
		fmt.Println("already here", x)
	}
	for _, x := range res.Failed {
		fmt.Println("failed", x)
	}
	return nil
}

// ensureSessionHooks installs, once per agent, the hooks that start each
// session with its memories and hand each finished session to agent-hub.
// Codex runs a new hook only after the user trusts it there.
func ensureSessionHooks(ctx context.Context, prefs *settings.Store, addr string) {
	hooks, err := prefs.Hooks(ctx)
	if err != nil {
		return
	}
	names := map[string]string{"claude": "Claude Code", "codex": "Codex"}
	// The pair Stop hook was retired: under Codex it could not tell its
	// windows apart. Room messages now reach an agent when it is idle.
	for _, h := range hooks {
		if strings.Contains(h.Command, "/api/rooms/hook") {
			if err := prefs.DeleteHook(ctx, h.ID); err != nil {
				log.Printf("removing the pair Stop hook: %v", err)
			}
		}
	}
	for _, agent := range []string{"claude", "codex"} {
		for _, want := range []struct{ event, path, desc string }{
			{"SessionStart", "/api/memories/hook", "agent-hub: start each " + names[agent] + " session with the memories for its folder"},
			{"SessionEnd", "/api/sessions/end", "agent-hub: when a " + names[agent] + " session ends, count what it used and propose what to keep"},
		} {
			url := "http://" + addr + want.path + "?agent=" + agent
			// Codex holds a SessionEnd hook to 3 seconds and warns about
			// more on every run; curl gives up first.
			h := settings.Hook{Event: want.event, Timeout: 3, Claude: agent == "claude", Codex: agent == "codex",
				Command:     "curl -sf -m 2 -X POST -H 'Content-Type: application/json' --data-binary @- \"" + url + "\" || true",
				Description: want.desc}
			// The hook as agent-hub wrote it before the limit was known.
			// Only that exact one is upgraded; anything else naming the
			// URL is the user's and stays as it is.
			before := settings.Hook{Event: want.event, Timeout: 5, Claude: h.Claude, Codex: h.Codex,
				Command:     "curl -sf -m 3 -X POST -H 'Content-Type: application/json' --data-binary @- \"" + url + "\" || true",
				Description: want.desc}
			found := false
			for _, old := range hooks {
				if !strings.Contains(old.Command, url) {
					continue
				}
				found = true
				before.ID = old.ID
				if old == before {
					h.ID = old.ID
					if _, err := prefs.PutHook(ctx, h); err != nil {
						log.Printf("%s hook for %s: %v", want.event, agent, err)
					}
				}
			}
			if found {
				continue
			}
			if _, err := prefs.PutHook(ctx, h); err != nil {
				log.Printf("%s hook for %s: %v", want.event, agent, err)
			}
		}
	}
}

// libraryRoles lets room members work as the agents in the library.
type libraryRoles struct{ lib *library.Store }

func (l libraryRoles) Role(ctx context.Context, name string) (string, string, error) {
	all, err := l.lib.List(ctx, library.Agent)
	if err != nil {
		return "", "", err
	}
	for _, a := range all {
		if strings.EqualFold(a.Name, strings.TrimSpace(name)) {
			it, err := l.lib.Get(ctx, library.Agent, a.Name)
			if err != nil {
				return "", "", err
			}
			return it.Name, it.Body, nil
		}
	}
	return "", "", library.ErrNotFound
}

func (l libraryRoles) RoleNames(ctx context.Context) []string {
	all, _ := l.lib.List(ctx, library.Agent)
	names := make([]string, 0, len(all))
	for _, a := range all {
		names = append(names, a.Name)
	}
	return names
}
