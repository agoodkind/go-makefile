FROM scratch AS tools
ADD --checksum=sha256:cf1a81eab35035ee1faca1ab4dc8a6f6c81973efa20b5a6eb07de5fac1840dea https://github.com/JuliaBinaryWrappers/libdmg_hfsplus_jll.jl/releases/download/libdmg_hfsplus-v0.5.1+0/libdmg_hfsplus.v0.5.1.x86_64-linux-gnu.tar.gz /dmg.tar.gz
ADD --checksum=sha256:dbe85cedd8ee4217b64e9a0e4c2aef92ab8bcaaa41f20bde99781ff02e600002 https://github.com/indygreg/apple-platform-rs/releases/download/apple-codesign/0.29.0/apple-codesign-0.29.0-x86_64-unknown-linux-musl.tar.gz /rcodesign.tar.gz

FROM debian:trixie-slim@sha256:faa19aad47c2bab02ff384beff2e98af8a452d6a089015a639b502e123d48979
RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates libbz2-1.0 liblzfse-dev liblzma5 libssl3t64 libzstd1 xorriso zlib1g \
    && rm -rf /var/lib/apt/lists/*
RUN --mount=from=tools,target=/tools tar -xzf /tools/dmg.tar.gz -C /usr/local bin/dmg \
    && tar -xzf /tools/rcodesign.tar.gz -C /usr/local/bin --strip-components=1 --wildcards '*/rcodesign'
WORKDIR /release
ENTRYPOINT ["/usr/local/bin/go-mk", "release-dmg"]
