# Brainy Python SDK (`brainy-memory`)

Zero-dependency Python client for [Brainy](../../README.md).

## Install

```bash
pip install -e ./sdk/python
```

## Quick Start

```python
from brainy_sdk import BrainyClient

client = BrainyClient("http://127.0.0.1:8080", tenant_id="acme", api_key="bk_live_...")

client.ingest(
    subject_id="user-1",
    messages=[{"role": "user", "content": "Never use exclamation marks in brand copy."}],
)

hits = client.search(subject_id="user-1", query="brand voice rules", limit=20)
ans = client.recall(subject_id="user-1", query="What are our brand voice rules?", mode="answer", synthesis="auto")
```
