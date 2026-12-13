FROM debian:bookworm-slim
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends rpm createrepo-c python3 gnupg && rm -rf /var/lib/apt/lists/*
WORKDIR /src
