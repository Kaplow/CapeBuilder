// Cape Builder launcher: serves the planner on this PC only and shows it in its own window.
package main

import (
	"bytes"
	"compress/gzip"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed app.html.gz
var pageGz []byte

//go:embed app.ico
var icon []byte

//go:embed bridge.html
var bridge []byte

const title = "Cape Builder"

type app struct {
	dir, statePath, token, host string
	page                        []byte
	ping, bye                   atomic.Int64
	mu                          sync.Mutex
	ok                          map[string]bool
	ver, exe                    string
	busy                        atomic.Bool
	fresh                       atomic.Bool // a new version is in place
	key                         string      // lets a second start hand over the file it was given
	want                        chan string // builds Windows asked us to open
}

type state map[string]json.RawMessage

func (s state) str(k string) (v string) { json.Unmarshal(s[k], &v); return }
func (s state) yes(k string) (v bool)   { json.Unmarshal(s[k], &v); return }
func (s state) set(k string, v any)     { b, _ := json.Marshal(v); s[k] = b }

func plain(e error) error {
	var p *fs.PathError
	var l *os.LinkError
	if errors.As(e, &p) {
		return fmt.Errorf("Windows said: %v", p.Err)
	}
	if errors.As(e, &l) {
		return fmt.Errorf("Windows said: %v", l.Err)
	}
	return e
}

func writeSafe(p string, b []byte) error {
	if e := os.MkdirAll(filepath.Dir(p), 0o755); e != nil {
		return e
	}
	t := p + ".tmp"
	if e := os.WriteFile(t, b, 0o644); e != nil {
		return e
	}
	return os.Rename(t, p)
}

var badCh = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]`)
var badNm = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com\d|lpt\d)(\..*)?$`)

func (a *app) file(n string) (string, error) {
	n = strings.TrimRight(strings.TrimSpace(badCh.ReplaceAllString(n, " ")), ". ")
	if n == "" || badNm.MatchString(n) || len(n) > 120 {
		return "", errors.New("That name can't be used for a file. Try another one.")
	}
	return filepath.Join(a.dir, n+".cape"), nil
}

// Only files the user picked in a Windows file window can be opened or saved.
func (a *app) allow(p string) {
	if p != "" {
		a.mu.Lock()
		a.ok[p] = true
		a.mu.Unlock()
	}
}
func (a *app) allowed(p string) bool { a.mu.Lock(); defer a.mu.Unlock(); return p != "" && a.ok[p] }

func (a *app) load() state {
	s := state{}
	b, e := os.ReadFile(a.statePath)
	if e == nil {
		json.Unmarshal(b, &s)
	}
	if s == nil {
		s = state{}
	}
	return s
}
func (a *app) store(s state) {
	if b, e := json.Marshal(s); e == nil {
		writeSafe(a.statePath, b)
	}
}

func (a *app) list() []string {
	type it struct {
		n string
		t time.Time
	}
	var L []it
	es, _ := os.ReadDir(a.dir)
	for _, e := range es {
		n := e.Name()
		if e.IsDir() || !strings.EqualFold(filepath.Ext(n), ".cape") {
			continue
		}
		if i, er := e.Info(); er == nil {
			L = append(L, it{n[:len(n)-5], i.ModTime()})
		}
	}
	sort.Slice(L, func(i, j int) bool { return L[i].t.After(L[j].t) })
	o := []string{}
	for _, x := range L {
		o = append(o, x.n)
	}
	return o
}

func (a *app) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h, _, _ := net.SplitHostPort(r.RemoteAddr)
	pre := "/" + a.token + "/"
	if h != "127.0.0.1" || r.Host != a.host || !strings.HasPrefix(r.URL.Path, pre) {
		http.Error(w, "404 page not found", 404)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	p := strings.TrimPrefix(r.URL.Path, pre)
	if p == "" && r.Method == "GET" {
		a.ping.Store(time.Now().UnixMilli())
		a.bye.Store(0)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(a.page)
		return
	}
	if p == "app.ico" {
		w.Header().Set("Content-Type", "image/x-icon")
		w.Write(icon)
		return
	}
	if p == "handover" { // from a second start of this program, never from the page
		b, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
		if r.Method != "POST" || r.Header.Get("X-Cape-Key") != a.key || e != nil || !a.ask(string(b)) {
			http.Error(w, "404 page not found", 404)
		}
		return
	}
	if !strings.HasPrefix(p, "api/") || r.Method != "POST" || r.Header.Get("X-Cape") != "1" {
		http.Error(w, "404 page not found", 404)
		return
	}
	p = p[4:]
	a.ping.Store(time.Now().UnixMilli())
	body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<20))
	bad := func(e error) { http.Error(w, e.Error(), 400) }
	if e != nil && p != "bye" {
		bad(e)
		return
	}
	q := r.URL.Query()
	n, f := q.Get("n"), q.Get("p")
	switch p {
	case "ping":
	case "want": // the page waits here for a build that was double-clicked in Windows
		wait := 25 * time.Second
		if q.Get("now") != "" {
			wait = 0
		}
		select {
		case s := <-a.want:
			io.WriteString(w, s)
		default:
			select {
			case s := <-a.want:
				io.WriteString(w, s)
			case <-r.Context().Done():
			case <-time.After(wait):
			}
		}
	case "closing": // the page is holding the window open to ask its own question
		go keepOpen()
	case "update":
		b, e := a.checkUpdate()
		if e != nil {
			bad(e)
			return
		}
		w.Write(b)
	case "install":
		if !a.busy.CompareAndSwap(false, true) {
			http.Error(w, "The update is already running.", 409)
			return
		}
		defer a.busy.Store(false)
		if e := a.install(); e != nil {
			bad(e)
			return
		}
		a.fresh.Store(true)
	case "quit":
		go closeWindow()
	case "bye":
		if e == nil && len(body) > 0 {
			writeSafe(a.statePath, body)
		}
		a.bye.Store(time.Now().UnixMilli())
	case "auto":
		if e := writeSafe(a.statePath, body); e != nil {
			bad(e)
		}
	case "last":
		b, _ := os.ReadFile(a.statePath)
		w.Write(b)
	case "list":
		json.NewEncoder(w).Encode(a.list())
	case "read", "write", "delete":
		fp, e := a.file(n)
		var b []byte
		if e == nil {
			switch p {
			case "read":
				b, e = os.ReadFile(fp)
			case "write":
				if e = writeSafe(fp, body); e == nil {
					b = []byte(fp)
				}
			case "delete":
				e = os.Remove(fp)
			}
		}
		if e != nil {
			bad(e)
			return
		}
		w.Write(b)
	case "open", "save":
		if !a.allowed(f) {
			http.Error(w, "Pick the file first.", 403)
			return
		}
		if p == "open" {
			b, e := os.ReadFile(f)
			if e != nil {
				bad(plain(e))
				return
			}
			w.Write(b)
		} else if e := writeSafe(f, body); e != nil {
			bad(plain(e))
		}
	case "pickopen", "picksave":
		s, e := pickFile(p == "picksave", f, string(body))
		if e != nil {
			bad(e)
			return
		}
		a.allow(s)
		io.WriteString(w, s)
	default:
		http.Error(w, "404 page not found", 404)
	}
}

// picked is the build Windows started us with, as in a double-click or "Open with".
func picked(args []string) string {
	for _, s := range args {
		p, e := filepath.Abs(s)
		if e != nil {
			continue
		}
		if i, e := os.Stat(p); e == nil && i.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

// ask queues a build for the page to open.
func (a *app) ask(p string) bool {
	if i, e := os.Stat(p); e != nil || !i.Mode().IsRegular() {
		return false
	}
	a.allow(p)
	select {
	case a.want <- p:
		return true
	default:
		return false
	}
}

// handOver gives the build to the Cape Builder that is already open.
func handOver(u, key, p string) bool {
	r, e := http.NewRequest("POST", u+"handover", strings.NewReader(p))
	if e != nil {
		return false
	}
	r.Header.Set("X-Cape-Key", key)
	x, e := (&http.Client{Timeout: 5 * time.Second}).Do(r)
	if e != nil {
		return false
	}
	x.Body.Close()
	return x.StatusCode == 200
}

func alive(u string) bool {
	c := http.Client{Timeout: 1500 * time.Millisecond}
	r, e := c.Get(u + "app.ico")
	if e != nil {
		return false
	}
	r.Body.Close()
	return r.StatusCode == 200
}

func openWindow(u, prof string) *exec.Cmd {
	for _, b := range browsers() {
		if _, e := os.Stat(b); e != nil {
			continue
		}
		c := exec.Command(b, "--app="+u, "--user-data-dir="+prof, "--no-first-run", "--no-default-browser-check", "--disable-sync", "--disable-extensions")
		if c.Start() == nil {
			return c
		}
	}
	return nil
}

// run shows the window and comes back once it is closed.
func (a *app) run(u, prof string) {
	done := make(chan struct{})
	a.bye.Store(0)
	t0 := time.Now()
	if c := openWindow(u, prof); c != nil {
		browserPid.Store(uint32(c.Process.Pid))
		go func() { c.Wait(); close(done) }()
	} else {
		openDefault(u)
		close(done)
	}
	gone, last, n := false, int64(0), 0
	for {
		time.Sleep(200 * time.Millisecond)
		if !gone {
			select {
			case <-done:
				if time.Since(t0) > 12*time.Second {
					time.Sleep(400 * time.Millisecond)
					return
				}
				gone = true
			default:
			}
		}
		if b := a.bye.Load(); b != 0 && time.Now().UnixMilli()-b > 1200 {
			return
		}
		if p := a.ping.Load(); p != last {
			last, n = p, 0
			continue
		}
		if n++; gone && n > 450 {
			return
		}
	}
}

func base(p string) string {
	if p == "" {
		return ""
	}
	return filepath.Base(p)
}

// revert puts the last saved version back, for "Don't save".
func (a *app) revert(s state) {
	n := state{}
	if v := s.str("_saved"); v != "" {
		json.Unmarshal([]byte(v), &n)
		if n == nil {
			n = state{}
		}
		n["_f"] = s["_f"]
	}
	if s["_ui"] != nil {
		n["_ui"] = s["_ui"]
	}
	n.set("_dirty", false)
	a.store(n)
}

// closing runs after the window is gone. The page normally asked already; this
// only asks when it could not (the browser crashed or skipped the question).
// It returns false to open the window again.
func (a *app) closing() bool {
	s := a.load()
	if !s.yes("_dirty") {
		return true
	}
	if s.str("_ans") == "no" {
		a.revert(s)
		return true
	}
	nm := strings.TrimSuffix(base(s.str("_f")), ".cape")
	if nm == "" {
		nm = s.str("_name")
	}
	switch askSave(nm) {
	case 1:
		p := s.str("_f")
		if !a.allowed(p) {
			var e error
			if p, e = pickFile(true, p, nm); e != nil {
				message(e.Error())
				return false
			}
			if p == "" {
				return false
			}
		}
		o := map[string]json.RawMessage{}
		for k, v := range s {
			if !strings.HasPrefix(k, "_") {
				o[k] = v
			}
		}
		if (state(o)).str("name") == "" {
			state(o).set("name", strings.TrimSuffix(base(p), ".cape"))
			s["name"] = o["name"]
		}
		b, e := json.MarshalIndent(o, "", " ")
		if e == nil {
			e = writeSafe(p, b)
		}
		if e != nil {
			message("The build could not be saved there. " + plain(e).Error())
			return false
		}
		a.allow(p)
		s.set("_f", p)
		s.set("_dirty", false)
		delete(s, "_saved")
		a.store(s)
		return true
	case 2:
		a.revert(s)
		return true
	}
	return false
}

func dataDir() string {
	if d := os.Getenv("LOCALAPPDATA"); d != "" {
		return filepath.Join(d, "CapeBuilder")
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, "CapeBuilder")
}

func main() {
	z, e := gzip.NewReader(bytes.NewReader(pageGz))
	var page []byte
	if e == nil {
		page, e = io.ReadAll(z)
	}
	if e != nil {
		message("Cape Builder could not start: " + e.Error())
		return
	}
	d := dataDir()
	os.MkdirAll(d, 0o755)
	st := filepath.Join(d, "state.json")
	if _, e := os.Stat(st); e != nil {
		if b, e := os.ReadFile(filepath.Join(filepath.Dir(d), "KaplowBuilds", "state.json")); e == nil {
			writeSafe(st, b)
		}
	}
	rf, prof := filepath.Join(d, "running.txt"), filepath.Join(d, "window")
	file := picked(os.Args[1:])
	if b, e := os.ReadFile(rf); e == nil {
		if u, key, _ := strings.Cut(string(b), "\n"); strings.HasPrefix(u, "http://127.0.0.1:") && alive(u) {
			if file != "" && handOver(u, key, file) {
				showWindow()
				return
			}
			if openWindow(u, prof) == nil {
				openDefault(u)
			}
			return
		}
	}
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		message("Cape Builder could not start: " + e.Error())
		return
	}
	var k, k2 [16]byte
	rand.Read(k[:])
	rand.Read(k2[:])
	a := &app{dir: filepath.Join(documents(), title), statePath: st, token: hex.EncodeToString(k[:]), host: l.Addr().String(),
		page: bytes.Replace(page, []byte("</title>"), bytes.TrimSpace(bridge), 1), ok: map[string]bool{},
		key: hex.EncodeToString(k2[:]), want: make(chan string, 16)}
	a.ver = version(page)
	a.exe, _ = os.Executable()
	go sweep(a.exe)
	a.allow(a.load().str("_f"))
	if file != "" {
		a.ask(file)
	}
	a.ping.Store(time.Now().UnixMilli())
	u := fmt.Sprintf("http://%s/%s/", a.host, a.token)
	os.WriteFile(rf, []byte(u+"\n"+a.key), 0o600)
	defer os.Remove(rf)
	go http.Serve(l, a)
	if os.Getenv("CAPE_TEST") != "" {
		fmt.Println(u)
		select {}
	}
	for {
		a.run(u, prof)
		if a.fresh.Load() { // the build and its unsaved changes are in state.json
			os.Remove(rf)
			l.Close()
			a.reopen()
			os.Exit(0)
		}
		if a.closing() {
			return
		}
	}
}
