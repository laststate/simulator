# syntax=docker/dockerfile:1@sha256:572cebbc2b15e6f84c077742952674889cb63cd5e9b80abdffcbe587b6f19183
# Base images are pinned by manifest-list digest (see BEST-PRACTICES-EVIDENCE.md).
# Refresh digests with `docker buildx imagetools inspect <image>:<tag>`.
# Builder pinned digest corresponds to tag golang:1.26-alpine.
FROM golang:1.26-alpine@sha256:ecb67f987aa1a57794c91d19ade7ae0209f2f0f5496aaef9e6ae85ddf92d02ab AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/simulator .

# Runtime pinned digest corresponds to tag alpine:3.21.
FROM alpine:3.21@sha256:bc21487101ae47172509130ee1092cc273a831968d64b617776d1f69c81e42ab
RUN addgroup -S simulator && adduser -S -G simulator simulator
COPY --from=build /out/simulator /usr/local/bin/simulator
USER simulator
ENTRYPOINT ["simulator"]
