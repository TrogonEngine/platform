module github.com/trogonengine/platform/examples/ime-check

go 1.27.0

require (
	github.com/gogpu/gpucontext v0.32.3
	github.com/trogonengine/canvas v0.1.0-alpha.1
	github.com/trogonengine/platform v0.0.0
)

require (
	github.com/gogpu/gputypes v0.9.3 // indirect
	github.com/trogonengine/gpu v0.2.0-native.1.0.20270102144253-8fea553e21ad // indirect
	github.com/trogonengine/shader v0.22.9-0.20261224184219-0667a3184d7b // indirect
	golang.org/x/image v0.45.0 // indirect
	golang.org/x/sys v0.47.0 // indirect
	golang.org/x/text v0.41.0 // indirect
)

replace github.com/trogonengine/platform => ../..

exclude github.com/go-webgpu/goffi v0.6.8

exclude github.com/trogonengine/goffi v0.6.9-0.20261215015804-0008ff855f52
