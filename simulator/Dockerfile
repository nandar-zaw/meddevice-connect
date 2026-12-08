FROM python:3.13-slim
WORKDIR /app
ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1
COPY simulator/requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt
COPY proto/ proto/
COPY simulator/firmware.py simulator/run.py ./
RUN python -m grpc_tools.protoc -I proto --python_out=. --grpc_python_out=. proto/device.proto
USER 65532:65532
CMD ["python", "run.py"]
