FROM golang:1.27.5 AS builder
WORKDIR /go/src/lucos_images
COPY go.mod go.sum ./
RUN go mod download
COPY src/ ./src/
RUN CGO_ENABLED=0 go build -o lucos_images ./src
# Empty directories, so that new volumes start out owned by the non-root user.
RUN mkdir -p /data/db /data/files

FROM gcr.io/distroless/static-debian12:nonroot
ARG VERSION
ENV VERSION=$VERSION
COPY --from=builder /go/src/lucos_images/lucos_images /lucos_images
COPY --from=builder --chown=nonroot:nonroot /data /var/lib/images
USER nonroot
CMD ["/lucos_images"]
