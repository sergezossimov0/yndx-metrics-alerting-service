package lib

import (
	stdlog "log"
	xos "os"
)

func main() {
	xos.Exit(1) // want `call of os.Exit outside func main of package main`
}

func F() {
	stdlog.Fatalf("x %d", 1) // want `call of log.Fatalf outside func main of package main`
	stdlog.Fatal("x")        // want `call of log.Fatal outside func main of package main`
	stdlog.Println("ok")

	l := stdlog.New(xos.Stderr, "", 0)
	l.Fatal("x")        // want `call of log.Logger.Fatal outside func main of package main`
	l.Fatalf("x %d", 1) // want `call of log.Logger.Fatalf outside func main of package main`
	l.Fatalln("x")      // want `call of log.Logger.Fatalln outside func main of package main`
	l.Println("ok")

	// Indirect calls are a known limitation and are not reported.
	f := xos.Exit
	f(3)

	panic("lib panic") // want `use of built-in panic`
}
