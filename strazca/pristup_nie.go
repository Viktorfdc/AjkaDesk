//go:build !pristup

package main

// Vydanie prístup technikov nemá: službu nevytvorí, zvyšnú zruší a pokyn z HelpDesku ani nečíta.
// Kto by ovládol HelpDesk, nedostane tak cestu na počítač. Zapne sa až značkou „pristup“ pri zostavení.
const pristupTechnikov = false
