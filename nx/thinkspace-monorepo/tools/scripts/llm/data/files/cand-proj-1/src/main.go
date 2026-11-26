package main

import "fmt"

func main() {
	fmt.Println("Initializing service...")
	eng := NewProjectionEngine()
	startServerWithEngine(eng)
}

func startServerWithEngine(eng *ProjectionEngine) {
	fmt.Printf("Server started on :8080 (engine=%T)\n", eng)
}
