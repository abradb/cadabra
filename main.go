package main

import "github.com/abradb/cadabra/cmd"

func main() {
	cmd.SetVersion(Version)
	cmd.Execute()
}
