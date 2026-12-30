# Image for running wxingest as a Cloud Run job. Built from the repository
# root via Cloud Build (see run.sh and cloudbuild.yaml).
FROM --platform=$BUILDPLATFORM golang:1.26 AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -o /out/wxingest ./cmd/wxingest
RUN mkdir /out/empty

FROM gcr.io/distroless/static-debian12
WORKDIR /app
COPY --from=build /out/wxingest ./wxingest
COPY resources/ ./resources/
# util.findResourcesBasePath probes for a resources/videomaps directory; its
# contents (excluded via Dockerfile.dockerignore) are not needed by wxingest.
COPY --from=build /out/empty ./resources/videomaps/
# Which facilities to ingest atmos data for; see run.sh.
COPY cmd/wxingest/cloudrun/facilities.json ./facilities.json
ENTRYPOINT ["/app/wxingest"]
