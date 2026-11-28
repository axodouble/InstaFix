# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM golang:1.23 as app-builder

# Set destination for COPY
WORKDIR /app

# Download Go modules
COPY go.mod go.sum ./
RUN go mod download

# Copy the source code. Note the slash at the end, as explained in
# https://docs.docker.com/engine/reference/builder/#copy
COPY *.go ./
COPY handlers/ ./handlers/
COPY handlers/scraper/ ./handlers/scraper/
# NO-OP in case handlers/scraper/ was already copied previously
RUN true
COPY utils/ ./utils/
COPY views/ ./views/

# This is the architecture you’re building for, which is passed in by the builder.
# Placing it here allows the previous steps to be cached across architectures.
ARG TARGETARCH

# Build
RUN GOOS=linux GOARCH=$TARGETARCH go build -tags netgo,osusergo -ldflags '-extldflags "-static"'

# Run in scratch container
FROM scratch
# the test program:
COPY --from=app-builder /app/instafix /instafix
# the static assets served at runtime (http.ServeFile reads them from disk):
COPY --from=app-builder /app/views/style.css /views/style.css
COPY --from=app-builder /app/views/home.js /views/home.js
COPY --from=app-builder /app/views/jas.svg /views/jas.svg
COPY --from=app-builder /app/views/jas_tile_light.svg /views/jas_tile_light.svg
COPY --from=app-builder /app/views/jas_tile_dark.svg /views/jas_tile_dark.svg
COPY --from=app-builder /app/views/jas_texture_light.svg /views/jas_texture_light.svg
COPY --from=app-builder /app/views/jas_texture_dark.svg /views/jas_texture_dark.svg
COPY --from=app-builder /app/views/jas_texture_light_transparent.svg /views/jas_texture_light_transparent.svg
COPY --from=app-builder /app/views/jas_texture_dark_transparent.svg /views/jas_texture_dark_transparent.svg
# the tls certificates:
# NB: this pulls directly from the upstream image, which already has ca-certificates:
COPY --from=alpine:latest /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/

# Optional:
# To bind to a TCP port, runtime parameters must be supplied to the docker command.
# But we can document in the Dockerfile what ports
# the application is going to listen on by default.
# https://docs.docker.com/engine/reference/builder/#expose
EXPOSE 3000

# Run the app
ENTRYPOINT ["/instafix"]
