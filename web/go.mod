// This file makes web/ its own module so that the Go tool skips the
// frontend and its node_modules (some npm packages ship .go files).
module github.com/njts/omnidelta/web

go 1.26.0
