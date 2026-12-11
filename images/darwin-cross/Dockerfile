FROM scratch AS archives
ADD --checksum=sha256:fd8e69ccb112308b60e4d2af96dab4f862f92118d115a10510bd6bfd8f52285b https://github.com/ccache/ccache/releases/download/v4.14.4/ccache-4.14.4-linux-x86_64-musl-static.tar.xz /ccache.tar.xz
ADD --checksum=sha256:83b71181fb62b4fe8f26067a9321448572e7a43bd04ff6c7f54a24c33698f16d https://github.com/Kitware/CMake/releases/download/v4.5.1/cmake-4.5.1-linux-x86_64.tar.gz /cmake.tar.gz

FROM ghcr.io/goreleaser/goreleaser-cross:v1.27.3-7@sha256:91549420904aa33c337c1a7f80158fae9fb37e810ec6bb77abf0a65e87ff51a4

LABEL org.opencontainers.image.source="https://github.com/agoodkind/go-makefile"

RUN --mount=from=archives,target=/archives tar -xJf /archives/ccache.tar.xz --directory=/usr/local/bin --strip-components=1 --wildcards "*/ccache" \
    && tar -xzf /archives/cmake.tar.gz --directory=/usr/local --strip-components=1
