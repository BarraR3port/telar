## What and why

<!-- One behaviour per PR. What changed, and what failure or need drove it. -->

## Verified

<!-- The exact commands you ran. -->

```
go test ./... && go vet ./... && gofmt -l .
xcodebuild -project app/telar.xcodeproj -scheme telar -configuration Debug test   # if app/ changed
```

## Checklist

- [ ] `version` bumped in `cmd/telar/main.go` (patch for a fix, minor for new behaviour), or the change touches no behaviour
- [ ] A test pins the new behaviour
- [ ] If this touches `dispatch.go`, `store.go` or `usage.go`: I read "Things that look like bugs and are not" in `CLAUDE.md`
