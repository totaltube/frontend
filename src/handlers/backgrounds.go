package handlers

func InitBackgrounds() {
	// Init some background goroutines
	for range 10 {
		go doCount()
	}
}
