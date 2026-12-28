FROM node:24-alpine AS frontend
WORKDIR /src
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY frontend/ ./
RUN npm run build

FROM golang:1.27-alpine AS backend
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /recondeck .

FROM alpine:3.24
# The server finds ../frontend/dist and ../data from backend/. A new volume takes over the
# owner of /app/data.
RUN adduser -D -H recondeck && install -d -o recondeck -g recondeck -m 700 /app/data
COPY --from=backend /recondeck /app/backend/recondeck
COPY --from=frontend /src/dist /app/frontend/dist
WORKDIR /app/backend
USER recondeck
EXPOSE 8080
CMD ["./recondeck"]
