FROM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_TIME=unknown
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags="-s -w \
      -X github.com/roman/kidstracker/internal/buildinfo.Version=${VERSION} \
      -X github.com/roman/kidstracker/internal/buildinfo.Commit=${COMMIT} \
      -X github.com/roman/kidstracker/internal/buildinfo.BuildTime=${BUILD_TIME}" \
    -o /out/kidstracker ./cmd/server

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
WORKDIR /app
COPY --from=build /out/kidstracker /app/kidstracker
COPY --from=build /src/web /app/web
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/app/kidstracker"]
