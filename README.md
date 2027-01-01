# Trogon Platform

Open windows, handle input and present frames in Go without cgo. The package name is `gogpu`.

**Requirements:** Go 1.27 or newer

Native builds require [Trogon Go](https://github.com/TrogonEngine/trogon-go/tree/236ccc7ed9e2e141f4d59c4b33043469541f84d8/trogon) for `runtime/native`. Run `./trogon/build.bash` in the fork, then use its `trogon/go` launcher with `GOWORK=off` in this module. The launcher disables cgo.

[Get started](GETTING_STARTED.md#install) · [Window lifecycle](GETTING_STARTED.md#open-a-window)

[Architecture](https://trogonengine.github.io/docs/platform/architecture/) · [Printing](https://trogonengine.github.io/docs/platform/printing/) · [All modules](https://trogonengine.github.io/docs/modules/) · [Changelog](https://trogonengine.github.io/docs/changelogs/platform/)
