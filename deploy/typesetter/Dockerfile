# syntax=docker/dockerfile:1

# The typesetter (cmd/typesetter): TeX Live, poppler, qpdf and librsvg behind
# a small HTTP server, for the examiners' test library (spec 40.5). Built by
# the Docker image workflow as nazacd/makonbook-typesetter, from the repo's
# root: docker build -f deploy/typesetter/Dockerfile .

FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY web/admin/go.mod web/admin/
COPY cmd/typesetter/ cmd/typesetter/
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/typesetter ./cmd/typesetter

FROM debian:bookworm-slim
RUN apt-get update \
 && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      texlive-latex-base texlive-latex-recommended texlive-latex-extra texlive-fonts-recommended \
      texlive-pictures lmodern poppler-utils qpdf librsvg2-bin \
 && rm -rf /var/lib/apt/lists/* /usr/share/doc/* /usr/share/man/* \
 && useradd --uid 10001 --no-create-home --shell /usr/sbin/nologin typesetter
COPY --from=build /out/typesetter /usr/local/bin/typesetter
USER 10001
ENV ADDR=:8090 TMPDIR=/tmp
EXPOSE 8090
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s CMD ["/usr/local/bin/typesetter", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/typesetter"]
