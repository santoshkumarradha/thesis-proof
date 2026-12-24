FROM golang:1.24-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /thesis-proof ./cmd/thesis-proof \
    && for t in darwin/arm64 darwin/amd64 linux/arm64 linux/amd64 windows/amd64 windows/arm64; do \
         CGO_ENABLED=0 GOOS=${t%/*} GOARCH=${t#*/} go build -trimpath -ldflags="-s -w" -o /native/${t%/*}-${t#*/} ./cmd/thesis-proof || exit 1; \
       done

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates curl latexmk biber poppler-utils ghostscript \
      texlive-latex-extra texlive-plain-generic texlive-fonts-recommended texlive-fonts-extra texlive-science \
      texlive-publishers texlive-bibtex-extra texlive-pictures texlive-xetex texlive-luatex \
      texlive-lang-european texlive-lang-french texlive-lang-german texlive-lang-greek \
      lmodern cm-super tex-gyre fonts-texgyre texlive-lang-arabic \
    && rm -rf /var/lib/apt/lists/* /usr/share/doc /usr/share/man
# Claude Code, installed system-wide so that any user id can run it.
RUN curl -fsSL https://claude.ai/install.sh | bash \
    && install -m 0755 "$(readlink -f /root/.local/bin/claude)" /usr/local/bin/claude \
    && rm -rf /root/.local /root/.claude* /root/.cache
COPY --from=build /thesis-proof /usr/local/bin/thesis-proof
# The same program for each desktop system, handed out by the launcher scripts.
COPY --from=build /native /native
ENV HOME=/tmp DISABLE_AUTOUPDATER=1 CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1
WORKDIR /work
ENTRYPOINT ["thesis-proof"]
