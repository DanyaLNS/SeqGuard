FROM node:22.22.0-bookworm-slim AS frontend
WORKDIR /src
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci
COPY frontend/ ./
RUN npm run build

FROM golang:1.26.11-bookworm AS backend
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 go build -mod=readonly -trimpath -o /out/seqguard ./cmd/server

FROM scratch
COPY --from=backend /out/seqguard /seqguard
COPY --from=frontend /src/dist /web
ENV FRONTEND_DIR=/web HTTP_ADDR=:8080 GIN_MODE=release
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/seqguard"]
