# A static tmux, mounted read-only into every Sandbox to run its Sessions.
FROM alpine:3.22 AS build
ARG TMUX_VERSION=3.8a
RUN apk add --no-cache build-base bison pkgconf curl libevent-dev libevent-static ncurses-dev ncurses-static
RUN curl -fsSL https://github.com/tmux/tmux/releases/download/${TMUX_VERSION}/tmux-${TMUX_VERSION}.tar.gz | tar xz \
 && cd tmux-${TMUX_VERSION} \
 && ./configure --enable-static --prefix=/usr \
 && make -j"$(nproc)" \
 && strip tmux \
 && cp tmux /tmux

FROM scratch
COPY --from=build /tmux /tmux
