package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"syscall"
	"time"
)

// serve answers with the start it is, and replaces itself by its own program on /restart,
// handing over the two listening sockets.
func serve() {
	start, _ := strconv.Atoi(os.Getenv("START"))
	var fds [2]int
	var lns [2]net.Listener
	for i, a := range []string{"127.0.0.1", "[::1]"} {
		if start == 0 {
			ln, err := net.Listen("tcp", a+":"+os.Getenv("PORT")); if err != nil { panic(err) }
			lns[i] = ln
		} else {
			fd, _ := strconv.Atoi(os.Getenv("FD" + strconv.Itoa(i)))
			ln, err := net.FileListener(os.NewFile(uintptr(fd), "door")); if err != nil { panic(err) }
			lns[i] = ln
		}
		f, err := lns[i].(*net.TCPListener).File(); if err != nil { panic(err) }
		fds[i] = int(f.Fd())
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/restart" {
			io.WriteString(w, "restarting")
			go func() {
				time.Sleep(300 * time.Millisecond) // the node closing its storage
				env := []string{"PORT=" + os.Getenv("PORT"), "START=" + strconv.Itoa(start+1)}
				for i, fd := range fds { syscall.CloseOnExec(fd); syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_SETFD, 0); env = append(env, fmt.Sprintf("FD%d=%d", i, fd)) }
				self, _ := os.Executable()
				panic(syscall.Exec(self, []string{self, "serve"}, env))
			}()
			return
		}
		fmt.Fprintf(w, "start %d pid %d", start, os.Getpid())
	})
	if start > 0 { time.Sleep(500 * time.Millisecond) } // the node opening its storage
	go http.Serve(lns[1], h)
	http.Serve(lns[0], h)
}

func main() {
	if len(os.Args) > 1 { serve(); return }
	port := "56999"
	self, _ := os.Executable()
	p, err := os.StartProcess(self, []string{self, "serve"}, &os.ProcAttr{Env: []string{"PORT=" + port}, Files: []*os.File{nil, os.Stdout, os.Stderr}})
	if err != nil { panic(err) }
	defer func() { p.Kill(); p.Wait() }()
	time.Sleep(300 * time.Millisecond)
	stop := time.Now().Add(8 * time.Second)
	stolen, tries := 0, 0
	done := make(chan bool)
	go func() {
		for time.Now().Before(stop) {
			for _, a := range []string{"127.0.0.1", "[::1]"} { tries++; if ln, err := net.Listen("tcp", a+":"+port); err == nil { stolen++; ln.Close() } }
			time.Sleep(200 * time.Microsecond)
		}
		done <- true
	}()
	c := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	seen, failed, slowest := map[string]int{}, map[string]int{}, time.Duration(0)
	next := time.Now().Add(time.Second)
	for time.Now().Before(stop) {
		path := "/"
		if time.Now().After(next) { path = "/restart"; next = next.Add(2 * time.Second) }
		t := time.Now(); r, err := c.Get("http://127.0.0.1:" + port + path)
		if err != nil { failed[err.Error()]++; continue }
		b, _ := io.ReadAll(r.Body); r.Body.Close(); seen[string(b)]++
		if d := time.Since(t); d > slowest { slowest = d }
		time.Sleep(5 * time.Millisecond)
	}
	<-done
	fmt.Println("answers:", seen); fmt.Println("failed:", failed); fmt.Println("slowest answer:", slowest.Round(time.Millisecond))
	fmt.Printf("port taken by another program: %d times out of %d tries\n", stolen, tries)
}
