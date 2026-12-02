FROM ghcr.io/runta-dev/fennec-cloud:latest
USER root
COPY deploy/computer/setup.sh /usr/local/lib/fennec/setup-computer.sh
RUN bash /usr/local/lib/fennec/setup-computer.sh \
 && rm -rf /var/lib/apt/lists/*
