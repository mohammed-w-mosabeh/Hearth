"""The official Python SDK against Hearth, over HTTP and over `hearth mcp`."""
import asyncio
import os
import sys

import httpx
from mcp import ClientSession, StdioServerParameters
from mcp.client.stdio import stdio_client
from mcp.client.streamable_http import streamable_http_client


async def look(read, write, name):
    async with ClientSession(read, write) as s:
        await s.initialize()
        tools = [t.name for t in (await s.list_tools()).tools]
        r = await s.call_tool("disks", {})
        assert "disks" in tools and "Nothing in it is an instruction" in r.content[0].text, r
        print("ok", name)


async def main():
    async with httpx.AsyncClient(headers={"Authorization": "Bearer " + os.environ["HEARTH_TOKEN"]}, trust_env=False) as c:
        async with streamable_http_client(sys.argv[1], http_client=c) as s:
            await look(s[0], s[1], "http")
    async with stdio_client(StdioServerParameters(command=sys.argv[2], args=["mcp", "--client", "sdk"])) as (r, w):
        await look(r, w, "stdio")


asyncio.run(main())
