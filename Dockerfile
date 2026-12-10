FROM --platform=$BUILDPLATFORM golang:1.27.5@sha256:6db9523eb7ed8157357b9730693b4f860d7b087b22b3beda68c31f222a90f3c4 AS build
WORKDIR /src
RUN mkdir -m 0700 /data
COPY go.* ./
RUN go mod download
COPY . .
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_DATE=unknown
RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w -X main.version=$VERSION -X main.commit=$COMMIT -X main.date=$BUILD_DATE" -o /server ./cmd/server

FROM alpine:3.25@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc AS audio-build
RUN apk add --no-cache build-base curl xz
WORKDIR /src
RUN curl --fail --location --proto '=https' --tlsv1.2 \
      https://ffmpeg.org/releases/ffmpeg-9.1.tar.xz -o ffmpeg-source.tar.xz \
    && echo '1a4d394ae63d190a526cd052eb4415c156b5c5e2df37efab41a7de0b8fde2433  ffmpeg-source.tar.xz' | sha256sum -c - \
    && tar -xf ffmpeg-source.tar.xz
RUN curl --fail --location --proto '=https' --tlsv1.2 \
      https://musl.libc.org/releases/musl-1.2.6.tar.gz -o musl-source.tar.gz \
    && echo '1adad96eddb3a2eb0cacb3e363b0046568925fcdd75cf8b0503f2139df1f693d64730779ca0ce8131b7624ab2d37f4247bb1d3393c523de6e30d2b1d7732555c  musl-source.tar.gz' | sha512sum -c - \
    && tar -xf musl-source.tar.gz \
    && mkdir -p /out/share/musl \
    && cp musl-1.2.6/COPYRIGHT musl-source.tar.gz /out/share/musl/
WORKDIR /src/ffmpeg-9.1
RUN ./configure --prefix=/out --disable-autodetect --disable-network --disable-x86asm \
      --disable-gpl --disable-nonfree --disable-shared --enable-static \
      --disable-debug --disable-doc --disable-everything --disable-ffprobe --disable-ffplay \
      --enable-ffmpeg --enable-indev=lavfi \
      --enable-filter=aevalsrc,afade,adelay,apad,aformat,aresample,anull,abuffer,abuffersink \
      --enable-decoder=pcm_f64le --enable-encoder=aac --enable-muxer=adts \
      --enable-protocol=pipe --extra-ldflags=-static \
    && make -j2 && make install \
    && mkdir -p /out/share/ffmpeg \
    && cp COPYING.LGPLv2.1 /out/share/ffmpeg/ \
    && cp /src/ffmpeg-source.tar.xz /out/share/ffmpeg/
RUN /out/bin/ffmpeg -nostdin -hide_banner -loglevel error \
      -f lavfi -i 'aevalsrc=0.01*sin(2*PI*440*t):s=24000:d=1' \
      -af 'afade=t=in:d=0.2,afade=t=out:st=0.8:d=0.2,adelay=900:all=1,apad=pad_dur=0.3' \
      -c:a aac -profile:a aac_low -ar 24000 -ac 1 -b:a 64000 -threads 1 \
      -f adts pipe:1 > /tmp/encoder-check.aac

FROM scratch
COPY --from=audio-build /out/bin/ffmpeg /usr/local/bin/ffmpeg
COPY --from=audio-build /out/share/ffmpeg /usr/share/ffmpeg
COPY --from=audio-build /out/share/musl /usr/share/musl
COPY Dockerfile /usr/share/ffmpeg/Dockerfile
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY LICENSE LICENSE.websocket LICENSE.go-opus LICENSE.simd LICENSE.webrtc /usr/share/doc/talk2horn/
COPY --from=build /server /server
COPY --from=build --chown=65532:65532 /data /data
ENV PATH=/usr/local/bin APP_ADDR=:8080 APP_DATA_DIR=/data
VOLUME ["/data"]
USER 65532:65532
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 CMD ["/server", "-healthcheck"]
ENTRYPOINT ["/server"]
