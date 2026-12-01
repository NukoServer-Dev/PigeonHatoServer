FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/pigeonhato .

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /out/pigeonhato /app/pigeonhato
ENV ADDR=0.0.0.0:5000
EXPOSE 5000
USER nonroot:nonroot
CMD ["/app/pigeonhato"]
