TAGS := webkit2_41

.PHONY: dev build deb clean

dev:
	wails dev -tags $(TAGS)

build:
	wails build -platform linux/amd64 -tags $(TAGS)

deb: build
	./build_deb.sh 0.1.0

clean:
	rm -rf build/bin frontend/dist dist
