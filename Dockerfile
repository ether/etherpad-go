FROM debian:bookworm-slim AS cache

RUN apt-get update && apt-get install -y ca-certificates && rm -rf /var/lib/apt/lists/*


FROM golang:bookworm AS backend
WORKDIR /app

RUN go install github.com/a-h/templ/cmd/templ@latest
COPY ./go.mod ./go.sum ./
RUN go mod download

COPY . .

# Pre-built assets from CI
COPY ./assets/js/admin ./assets/js/admin
COPY ./assets/js/timeslider/assets/timeslider.js ./assets/js/timeslider/assets/timeslider.js
COPY ./assets/js/pad/assets/pad.js ./assets/js/pad/assets/pad.js
COPY ./assets/js/welcome/assets/welcome.js ./assets/js/welcome/assets/welcome.js
COPY ./assets/js/sheet/assets/sheet.js ./assets/js/sheet/assets/sheet.js
COPY ./assets/js/slides/assets/slides.js ./assets/js/slides/assets/slides.js
COPY ./assets/css/build ./assets/css/build

RUN templ generate
# Static: the runtime image is scratch, without a C library or loader, so a
# cgo build (the default in golang:bookworm) would not start there.
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o app .


FROM alpine:3.25 AS busybox
# The shell's tools for looking around the container (issue 413), on
# purpose without network tools (wget, nc, ...).
ARG SHELL_APPLETS="sh ls cat less head tail grep find vi env ps df du pwd echo test readlink id touch mkdir cp mv rm chmod"
RUN apk add --no-cache busybox-static \
    && mkdir -p /rootfs/bin \
    && cp /bin/busybox.static /rootfs/bin/busybox \
    && for applet in $SHELL_APPLETS; do ln -s /bin/busybox /rootfs/bin/$applet; done \
    && ln -s /etherpad-go /rootfs/app \
    && mkdir -p /writable/var /writable/data /writable/tmp \
    && chmod 1777 /writable/tmp

FROM scratch AS runtime
EXPOSE 3000

ENV NODE_ENV=production
# The server runs as an unprivileged user. It writes to /var (the SQLite
# database var/etherpad.db and the update state) and to /data (settings.json
# saved in the admin UI); both belong to that user in the image. A volume
# or host directory mounted there must be writable for 65532: one from an
# image before this one belongs to root; hand it over once with
# docker run --rm -v <volume>:/var alpine chown -R 65532:65532 /var
# /tmp is there for temporary files (the PDF export embeds the pad, the PDF
# import restores it, through a temporary directory).
# The root (assets, /APIKEY.txt, relative favicon paths) stays /.
ENV ETHERPAD_SETTINGS_PATH=/
ENV ETHERPAD_SETTINGS_FILE=/data/settings.json
# Named like in the README, and on PATH: `docker exec <container>
# etherpad-go config show`, or a shell (busybox) with `docker exec -it
# <container> sh` (busybox: sh, ls, cat, vi, ...). /app stays as a link for deployments that start /app.
COPY --from=backend /app/app /etherpad-go
COPY --from=busybox /rootfs /
COPY --from=busybox --chown=65532:65532 /writable/ /


COPY --from=cache /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
ENV PATH="/:/bin"
USER 65532:65532
ENTRYPOINT ["/etherpad-go"]
