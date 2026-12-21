package main

import (
	"log"
	"os"
)

type T struct{}

func (T) Exit(int) {}

func (T) main() {
	os.Exit(5) // want `call of os.Exit outside func main of package main`
}

func helper() {
	os.Exit(2)          // want `call of os.Exit outside func main of package main`
	log.Fatalln("help") // want `call of log.Fatalln outside func main of package main`
}

func main() {
	defer func() { log.Fatal("closure in main") }()
	if len(os.Args) > 5 {
		panic("boom") // want `use of built-in panic`
	}
	T{}.Exit(1)
	helper()
	log.Fatalf("fatal %d", 1)
	log.New(os.Stderr, "", 0).Fatal("logger in main")
	os.Exit(0)
}
