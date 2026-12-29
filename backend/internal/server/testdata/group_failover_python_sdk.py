"""Optional real-SDK smoke driver for the local-only Go HTTP fixture."""

import asyncio
import json
import sys

from openai import AsyncOpenAI, DefaultAsyncHttpxClient


async def main():
    # Pin retries off: every upstream attempt must originate in the gateway.
    async with AsyncOpenAI(
        api_key="sk-local-sdk-fixture",
        base_url=sys.argv[1] + "/v1",
        max_retries=0,
        timeout=10,
        http_client=DefaultAsyncHttpxClient(trust_env=False),
    ) as client:
        events = await client.responses.create(
            model="gpt-5.1", input="local SDK fixture", stream=True
        )
        async for event in events:
            print(json.dumps(event.model_dump(), separators=(",", ":")), flush=True)


if __name__ == "__main__":
    asyncio.run(main())
