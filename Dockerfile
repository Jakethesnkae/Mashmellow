FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN apk add --no-cache make && make server && mkdir /data

FROM scratch
COPY --from=build /src/bin/mashmellow-server /mashmellow-server
COPY --from=build --chown=65532:65532 /data /data
USER 65532:65532
ENV MASHMELLOW_ADDR=:8080 MASHMELLOW_DATA=/data
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s CMD ["/mashmellow-server", "health"]
ENTRYPOINT ["/mashmellow-server"]
