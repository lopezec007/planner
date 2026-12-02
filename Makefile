.PHONY: build test e2e run demo clean dist install rehearse android android-test android-release android-install

# Git description baked into the binary as the build id (see `planner -version`);
# the semantic version itself lives in main.go.
VERSION ?= $(shell git describe --tags --match 'v*' --always --dirty 2>/dev/null || echo dev)
LDFLAGS  = -X main.build=$(VERSION)

# A scratch database for `make run` / `make demo` (its name must end in _dev).
DEV_DB ?= postgres:///planner_dev?host=/var/run/postgresql

build:
	go build -ldflags "$(LDFLAGS)" -o planner .

# Database tests need PLANNER_TEST_DATABASE_URL (see internal/testdb); they skip without it.
test:
	go vet ./... && go test ./...

# Needs PLANNER_E2E_DATABASE_URL (see e2e/playwright.config.js).
e2e:
	cd e2e && (test -d node_modules || npm install) && npx playwright test

# Run against the dev database on http://127.0.0.1:8080, serving the UI straight from static/ so
# edits show on reload. There is no portal in front, so nobody logs in: every request is taken
# to be from DEV_USER, one of the demo data's users (make demo first).
DEV_USER ?= Evan
run: build
	./planner -addr 127.0.0.1:8080 -db "$(DEV_DB)" -static static -dev-user "$(DEV_USER)"

# Wipe the dev database and fill it with made-up users and work (schemas core and planner, as
# the installed service has them).
demo: build
	go run ./cmd/devtool reset "$(DEV_DB)" && go run ./cmd/devtool users "$(DEV_DB)" Evan Sam Alex
	scripts/seed.sh --db "$(DEV_DB)" ./planner

# Static linux/amd64 binary for deployment (pure Go, no cgo, also the SQLite driver that
# `planner import-sqlite` reads a 1.x file with: runs on any x86-64 Linux, including Debian 13).
dist:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w $(LDFLAGS)" -o dist/planner .
	@echo "built dist/planner ($(VERSION))"

# Install behind the Burrow portal on this machine (needs root, and Burrow installed). Builds
# the binary if Go is available; otherwise pass a prebuilt one: make install BIN=dist/planner
install:
	./deploy/install.sh $(BIN)

# Rehearse everything deploy/ does, as root in a throwaway namespace (burrow's
# deploy/rehearse): Planner 1.8.0 installed and filled, moved behind Burrow, every answer
# compared, the way back, the purge. Needs the burrow checkout beside this one and no sudo.
rehearse:
	./deploy/rehearse.sh

# Android app (android/): needs a JDK and the Android SDK, see android/SETUP.md.
# Non-login shells may not have sourced /etc/profile.d/android.sh, so fall
# back to the standard location.
export ANDROID_HOME ?= /opt/android-sdk

android:
	cd android && ./gradlew assembleDebug
	@echo "built android/app/build/outputs/apk/debug/app-debug.apk"

android-test:
	cd android && ./gradlew test

# Signed release APK (android/keystore.properties must exist) copied to dist/.
android-release:
	cd android && ./gradlew assembleRelease
	mkdir -p dist
	cp android/app/build/outputs/apk/release/app-release.apk dist/planner-$(VERSION).apk
	@echo "built dist/planner-$(VERSION).apk"

# Install the debug build on the phone on adb.
android-install:
	cd android && ./gradlew installDebug

clean:
	rm -f planner
	rm -rf dist
