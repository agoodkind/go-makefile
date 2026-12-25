package main

import "fmt"

var (
	Fingerprint = "development"
	Flavor      = "local"
	Version     = "dev"
)

func main() {
	fmt.Print(Fingerprint, " ", Flavor, " ", Version)
}
