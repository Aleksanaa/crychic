module crychic

go 1.27.4

require (
	github.com/ebitengine/purego v0.11.3
	github.com/liustack/sqlite v0.5.0
	github.com/makiuchi-d/gozxing v0.1.1
	github.com/nsgo-dev/nsgo v0.5.1-nightly.20261207.0.20261207132225-13dd14119ec8
	github.com/rs/zerolog v1.35.1
	github.com/tidwall/gjson v1.21.2
	go.mau.fi/gomuks v0.2611.1
	go.mau.fi/util v0.11.2-0.20261205133311-5cfd6c81412a
	golang.org/x/image v0.48.0
	maunium.net/go/mautrix v0.33.1-0.20261205133411-249f13e18955
)

require (
	cloud.google.com/go/compute/metadata v0.10.0 // indirect
	filippo.io/edwards25519 v1.2.0 // indirect
	github.com/alecthomas/chroma/v2 v2.27.0 // indirect
	github.com/andybalholm/brotli v1.3.0 // indirect
	github.com/clipperhouse/displaywidth v0.11.0 // indirect
	github.com/clipperhouse/uax29/v2 v2.7.0 // indirect
	github.com/davecgh/go-spew v1.1.1 // indirect
	github.com/dlclark/regexp2/v2 v2.14.0 // indirect
	github.com/gdamore/encoding v1.0.1 // indirect
	github.com/gdamore/tcell/v3 v3.6.0 // indirect
	github.com/google/jsonschema-go v0.4.3 // indirect
	github.com/google/licenseclassifier/v2 v2.0.0 // indirect
	github.com/lucasb-eyer/go-colorful v1.4.1 // indirect
	github.com/mattn/go-colorable v0.1.14 // indirect
	github.com/mattn/go-isatty v0.0.20 // indirect
	github.com/mattn/go-sqlite3 v1.14.53 // indirect
	github.com/modelcontextprotocol/go-sdk v1.9.0 // indirect
	github.com/petermattis/goid v0.0.0-20261202000921-637b57f4e54c // indirect
	github.com/rivo/uniseg v0.4.7 // indirect
	github.com/rs/xid v1.6.0 // indirect
	github.com/segmentio/asm v1.2.1 // indirect
	github.com/segmentio/encoding v0.5.4 // indirect
	github.com/sergi/go-diff v1.4.5 // indirect
	github.com/tidwall/match v1.2.0 // indirect
	github.com/tidwall/pretty v1.3.1 // indirect
	github.com/tidwall/sjson v1.2.12 // indirect
	github.com/yosida95/uritemplate/v3 v3.0.2 // indirect
	github.com/yuin/goldmark v1.8.7 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/crypto v0.60.0 // indirect
	golang.org/x/exp v0.0.0-20261204235906-32bfc6760be1 // indirect
	golang.org/x/mod v0.43.0 // indirect
	golang.org/x/net v0.63.0 // indirect
	golang.org/x/oauth2 v0.38.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
	golang.org/x/term v0.48.0 // indirect
	golang.org/x/text v0.44.0 // indirect
	golang.org/x/time v0.16.0 // indirect
	golang.org/x/xerrors v0.0.0-20240903120638-7835f813f4da // indirect
	mvdan.cc/xurls/v2 v2.7.0 // indirect
	rsc.io/qr v0.2.0 // indirect
)

replace github.com/nsgo-dev/nsgo => github.com/crychic-dev/nsgo v0.0.0-20261211095813-cc3a5ccbe9dd

replace go.mau.fi/gomuks => github.com/crychic-dev/gomuks v0.0.0-20261210155304-956a269a2e6a

tool github.com/nsgo-dev/nsgo/cmd/nsgo
