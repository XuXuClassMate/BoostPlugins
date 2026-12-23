# BoostPlugins — OpenAI-compatible proxy image (bring your own upstream model server).
# Build:  docker build -t boostplugins:0.1.2 -f docker/Dockerfile .
# Run:    docker run --rm -p 1235:1235 \
#           -e LMS_URL=http://host.docker.internal:1234 \
#           --add-host=host.docker.internal:host-gateway \
#           boostplugins:0.1.2
# Then point any OpenAI client at http://127.0.0.1:1235/v1 and pick "<model>@<strategy>".
FROM python:3.12-slim

# Run unprivileged: the sandbox executes model-written code.
RUN useradd --create-home --uid 10001 boost

LABEL org.opencontainers.image.title="BoostPlugins" \
      org.opencontainers.image.description="Model-agnostic, inference-time capability plugins (math/code/instruction-check) — OpenAI-compatible proxy." \
      org.opencontainers.image.source="https://github.com/XuXuClassMate/BoostPlugins" \
      org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.version="0.1.2"

RUN pip install --no-cache-dir \
    "https://github.com/XuXuClassMate/BoostPlugins/releases/download/v0.1.2/boostplugins-0.1.2-py3-none-any.whl"

# Bind 0.0.0.0 so the proxy is reachable from outside the container.
# LMS_URL points at your model server on the host by default.
ENV BOOST_HOST=0.0.0.0 \
    BOOST_PORT=1235 \
    LMS_URL=http://host.docker.internal:1234 \
    BOOST_STRATEGIES=auto,math,code,check,cot,sc5,think \
    BOOST_PARALLEL=4

EXPOSE 1235
USER boost
HEALTHCHECK --interval=30s --timeout=3s --retries=3 \
  CMD python -c "import urllib.request; urllib.request.urlopen('http://127.0.0.1:1235/health', timeout=2)"
ENTRYPOINT ["boostplugins"]
