.DEFAULT_GOAL := test

.PHONY: test vet verify rtp cover

test:
	go test -race -count=1 ./...

vet:
	@test -z "$$(gofmt -l .)" || (gofmt -l . && echo "files above are not gofmt-formatted" && exit 1)
	go vet ./...

verify:
	go run ./cmd/verify --server-seed a3f1c2e4b5d6978812345678abcdef0123456789abcdef0123456789abcdef01 --client-seed player-seed-1 --difficulty EASY

rtp:
	go test -count=1 -v -run TestExactRTPTable ./game

cover:
	go test -count=1 -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out | tail -1
