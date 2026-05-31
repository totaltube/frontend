package internal

import "github.com/logocomune/botdetector"

var botDetector = botdetector.New()


func IsBot(userAgent string) bool {
	return botDetector.IsBot(userAgent)
}