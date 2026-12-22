module mupibox

go 1.26.0

toolchain go1.26.12

require github.com/mattn/go-sqlite3 v1.14.55

require github.com/coder/websocket v1.8.16

require golang.org/x/sys v0.51.0

require (
	github.com/grandcat/zeroconf v1.0.0
	github.com/skip2/go-qrcode v0.0.0-20200617195104-da1b6568686e
	golang.org/x/crypto v0.62.0
)

require (
	github.com/cenkalti/backoff v2.2.1+incompatible // indirect
	github.com/eclipse/paho.mqtt.golang v1.5.2
	github.com/gorilla/websocket v1.5.3 // indirect
	github.com/miekg/dns v1.1.27 // indirect
	golang.org/x/net v0.65.0 // indirect
	golang.org/x/sync v0.19.0 // indirect
)
