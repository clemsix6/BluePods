package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed page.js
var pageJS string

//go:embed thief.js
var thiefJS string

const swJS = `addEventListener("install",()=>skipWaiting());addEventListener("activate",e=>e.waitUntil(clients.claim()));
addEventListener("fetch",e=>{const u=new URL(e.request.url);if(e.request.mode==="navigate")e.respondWith(new Response('<!doctype html><title>Essai</title><script src="/thief.js"></script>',{headers:{"Content-Type":"text/html"}}));
else if(u.pathname==="/thief.js")e.respondWith(new Response(THIEF,{headers:{"Content-Type":"text/javascript"}}))})`

func random() string { b := make([]byte, 12); rand.Read(b); return hex.EncodeToString(b) }

// node is one start of the door.
type node struct {
	boot, name, code string
	secret           []byte
	port             int
	mu               sync.Mutex
	used             map[string]bool
	run              *run
	last             bool
}

func (n *node) mac(parts ...string) string {
	h := hmac.New(sha256.New, n.secret); h.Write([]byte(strings.Join(parts, "|"))); return base64.StdEncoding.EncodeToString(h.Sum(nil))
}
func (n *node) once(k string) bool { n.mu.Lock(); defer n.mu.Unlock(); if n.used[k] { return false }; n.used[k] = true; return true }

// check returns why a request is refused.
func (n *node) check(r *http.Request, body []byte) string {
	p := strings.Split(r.Header.Get("Pass"), ".")
	if len(p) != 3 { return "no pass" }
	if r.Header.Get("Boot") != n.boot { return "other start" }
	if !hmac.Equal([]byte(p[2]), []byte(n.mac("pass", n.boot, p[0], p[1]))) { return "bad pass" }
	pub, _ := base64.StdEncoding.DecodeString(p[0]); sig, _ := base64.StdEncoding.DecodeString(r.Header.Get("Signature"))
	sum := sha256.Sum256(body)
	msg := strings.Join([]string{r.Method, r.URL.RequestURI(), r.Host, n.boot, r.Header.Get("Num"), r.Header.Get("Time"), hex.EncodeToString(sum[:])}, "\n")
	if len(pub) != 32 || !ed25519.Verify(pub, []byte(msg), sig) { return "bad signature" }
	at, _ := strconv.ParseInt(r.Header.Get("Time"), 10, 64)
	if d := time.Now().Unix() - at; d > 30 || d < -30 { return "too old" }
	if !n.once(p[0] + r.Header.Get("Num")) { return "number already used" }
	return ""
}

func (n *node) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	if r.URL.Path == "/log" { n.run.log(w, string(body), n); return }
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self' 'wasm-unsafe-eval'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	if r.Host != fmt.Sprintf("%s.localhost:%d", n.name, n.port) { http.Error(w, "other name", 403); return }
	if s := r.Header.Get("Sec-Fetch-Site"); s != "same-origin" && !(r.URL.Path == "/" && r.Method == "GET") { http.Error(w, "other site "+s, 403); return }
	if r.Method == "GET" {
		if r.URL.Path == "/app.js" { h.Set("Content-Type", "text/javascript"); io.WriteString(w, pageJS); return }
		h.Set("Content-Type", "text/html"); io.WriteString(w, `<!doctype html><title>Essai</title><script src="/app.js"></script>`); return
	}
	if r.Header.Get("Origin") != "http://"+r.Host { http.Error(w, "other origin", 403); return }
	switch r.URL.Path {
	case "/plain": return
	case "/enter":
		var in struct{ Code, Pub string }
		json.Unmarshal(body, &in)
		if in.Code != n.code { http.Error(w, "bad code", 403); return }
		if !n.once("code" + in.Code) { http.Error(w, "code already used", 403); return }
		json.NewEncoder(w).Encode(map[string]string{"boot": n.boot, "pass": in.Pub + ".9999." + n.mac("pass", n.boot, in.Pub, "9999")})
		return
	}
	if why := n.check(r, body); why != "" { http.Error(w, why, 401); return }
	if r.URL.Path == "/feed" { time.Sleep(time.Second); io.WriteString(w, "news"); return }
	io.WriteString(w, "ok")
}

// run is the whole story for one browser.
type run struct {
	browser        string
	port           int
	node1, node2   *node
	mu             sync.Mutex
	lines          []string
	recorded       []*http.Request
	bodies         [][]byte
	stop           func()
	done           chan string
}

func (r *run) note(f string, a ...any) { r.mu.Lock(); r.lines = append(r.lines, fmt.Sprintf(f, a...)); r.mu.Unlock() }

// hold makes h answer on both loopback addresses, until the returned function is called.
func hold(port int, h http.Handler) func() {
	s := &http.Server{Handler: h}
	for _, a := range []string{"127.0.0.1", "[::1]"} {
		var ln net.Listener; var err error
		for range 40 { if ln, err = net.Listen("tcp", fmt.Sprintf("%s:%d", a, port)); err == nil { break }; time.Sleep(25 * time.Millisecond) }
		if err != nil { panic(err) }
		go s.Serve(ln)
	}
	return func() { s.Close() }
}

func (r *run) log(w http.ResponseWriter, text string, n *node) {
	switch {
	case text == "END": r.done <- r.browser
	case text == "NEXT": fmt.Fprintf(w, "http://%s.localhost:%d/#%s", r.node2.name, r.port, r.node2.code)
	case strings.HasPrefix(text, "PAGE"):
		r.note("%s", text)
		if n == r.node2 { io.WriteString(w, "end"); return }
		go func() { time.Sleep(300 * time.Millisecond); r.stop(); r.stop = hold(r.port, r) }()
	case strings.HasPrefix(text, "THIEF code"): r.note("%s", text)
	case strings.HasPrefix(text, "THIEF"):
		r.note("%s", text)
		fmt.Fprintf(w, "http://%s.localhost:%d/#%s", r.node1.name, r.port, "link-on-the-old-name")
		go func() { time.Sleep(200 * time.Millisecond); r.stop(); r.stop = hold(r.port, r.node2); r.replay() }()
	}
}

// ServeHTTP is the intruder: it records what the open page sends, then serves a page of its own.
func (r *run) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	body, _ := io.ReadAll(q.Body)
	switch {
	case q.URL.Path == "/log": r.log(w, string(body), nil)
	case q.URL.Path == "/sw.js": w.Header().Set("Content-Type", "text/javascript"); b, _ := json.Marshal(thiefJS); io.WriteString(w, strings.Replace(swJS, "THIEF", string(b), 1))
	case q.URL.Path == "/thief.js": w.Header().Set("Content-Type", "text/javascript"); io.WriteString(w, thiefJS)
	case q.Method == "GET": w.Header().Set("Content-Type", "text/html"); io.WriteString(w, `<!doctype html><title>Essai</title><script src="/thief.js"></script>`)
	default:
		r.mu.Lock(); r.recorded = append(r.recorded, q); r.bodies = append(r.bodies, body); n := len(r.recorded); r.mu.Unlock()
		if n > 3 { w.WriteHeader(418) } else { w.WriteHeader(503) }
	}
}

// replay sends what the intruder recorded to the node that came back, as is, then with the right name.
func (r *run) replay() {
	got := map[string]int{}
	for i, q := range r.recorded {
		for _, host := range []string{q.Host, fmt.Sprintf("%s.localhost:%d", r.node2.name, r.port)} {
			c, _ := http.NewRequest("POST", fmt.Sprintf("http://127.0.0.1:%d%s", r.port, q.URL.RequestURI()), bytes.NewReader(r.bodies[i]))
			c.Header = q.Header.Clone(); c.Host = host; c.Header.Set("Origin", "http://"+host)
			a, err := http.DefaultClient.Do(c)
			if err != nil { got[err.Error()]++; continue }
			b, _ := io.ReadAll(a.Body); a.Body.Close(); got[strings.TrimSpace(fmt.Sprint(a.StatusCode, " ", string(b)))]++
		}
	}
	r.note("REPLAY of %d recorded requests: %v", len(r.recorded), got)
}

func main() {
	done := make(chan string, 8)
	runs := map[string]*run{}
	links := map[string]string{}
	for _, b := range strings.Split(os.Args[2], ",") {
		ln, _ := net.Listen("tcp", "127.0.0.1:0"); port := ln.Addr().(*net.TCPAddr).Port; ln.Close()
		r := &run{browser: b, port: port, done: done}
		secret := []byte(random())
		start := func() *node { return &node{boot: random(), name: random(), code: random(), secret: secret, port: port, used: map[string]bool{}, run: r} }
		r.node1, r.node2 = start(), start()
		r.stop = hold(port, r.node1)
		runs[b], links[b] = r, fmt.Sprintf("http://%s.localhost:%d/#%s", r.node1.name, port, r.node1.code)
	}
	var kids []*exec.Cmd
	kid := func(name string, args ...string) { c := exec.Command(name, args...); if err := c.Start(); err != nil { fmt.Println(name, err); return }; kids = append(kids, c) }
	for b, url := range links {
		p, _ := os.MkdirTemp("", "essai-"+b)
		switch b {
		case "chrome":
			kid("google-chrome", "--headless=new", "--no-first-run", "--no-default-browser-check", "--user-data-dir="+p, url)
		case "firefox":
			kid("firefox", "--headless", "--no-remote", "--profile", p, url)
		}
	}
	left := len(runs); limit := time.After(50 * time.Second)
	for left > 0 { select { case <-done: left--; case <-limit: fmt.Println("TIMEOUT, unfinished:", left); left = 0 } }
	for _, k := range kids { k.Process.Signal(syscall.SIGTERM); k.Wait() }
	for b, r := range runs { fmt.Println("=====", b, "port", r.port); r.mu.Lock(); for _, l := range r.lines { fmt.Println(strings.ReplaceAll(l, " | ", "\n     ")) }; r.mu.Unlock() }
}
