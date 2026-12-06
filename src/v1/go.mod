module github.com/katemakarova/cuento/setup/v3

go 1.22

require (
	github.com/kate-makarova/cuento-cli/pkg v0.0.0
	golang.org/x/crypto v0.22.0
)

require (
	golang.org/x/sys v0.19.0 // indirect
	golang.org/x/term v0.19.0 // indirect
)

// The shared packages live in this repository; build them from the checkout.
replace github.com/kate-makarova/cuento-cli/pkg => ../../pkg
