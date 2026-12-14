# syntax=docker/dockerfile:1
# OpenPak Minecraft service: the Wii U leg (UDP 22960), its internal HTTP surface (20270) and the Java Edition 1.8.9 server it
# bridges to. The server jar is fetched on first start (the Minecraft EULA does not allow shipping it in an image).
FROM --platform=$BUILDPLATFORM golang:1.26-alpine@sha256:d8fb4fff81351d1107e8cf6e1e542e556dcb78bb55e70631c65813e4a4e685dd AS build
ARG TARGETOS TARGETARCH VERSION=dev
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -buildvcs=false \
    -ldflags="-s -w -X main.version=${VERSION}" -o /out/minecraft ./cmd/minecraft

# The world volume must remain writable by the mapped host owner. Migrate existing /data ownership before changing the image user.
FROM public.ecr.aws/docker/library/eclipse-temurin:8-jre@sha256:cba57bb506447fab0e462a01b9ef71b511a0c5cd182c5b05834702daa23cebff
COPY --from=build /out/minecraft /minecraft
ENV MINECRAFT_JAVA_DIR=/data
VOLUME /data
EXPOSE 20270 22960/udp
HEALTHCHECK --start-period=60s CMD ["/minecraft", "healthcheck"]
ENTRYPOINT ["/minecraft"]
