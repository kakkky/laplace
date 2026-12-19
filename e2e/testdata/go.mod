module e2e

go 1.27

require (
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/yuin/gopher-lua v1.1.1 // indirect
	go.uber.org/atomic v1.12.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
)

require (
	github.com/alicebob/miniredis/v2 v2.37.0
	github.com/kakkky/laplace v0.0.0
	github.com/redis/go-redis/v9 v9.24.1
)

replace github.com/kakkky/laplace => ../..
