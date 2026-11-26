package main

import "fmt"

func main() {
	fmt.Println("Initializing service...")
	startServer()
}

func startServer() {
	fmt.Println("Server started on :8080")
}
