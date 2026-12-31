"""Run manually with Python, MCP SDK, and Pillow. No live NOCA instance required."""
import asyncio
import base64
import hashlib
from pathlib import Path
import sys
import tempfile

async def probe():
    from PIL import Image
    from mcp import ClientSession, StdioServerParameters
    from mcp.client.stdio import stdio_client
    with tempfile.TemporaryDirectory() as td:
        root = Path(td)
        src = Path(__file__).with_name("sandrone_image.py").read_text()
        src = src.replace('ROOT = "/app/workspace"', 'ROOT = ' + repr(td))
        server = StdioServerParameters(command=sys.executable, args=["-I", "-c", src])
        async with stdio_client(server) as (r, w), ClientSession(r, w) as session:
            await session.initialize()
            assert [t.name for t in (await session.list_tools()).tools] == ["read_image"]
            name = "sandrone-input-" + "f"*32
            async def call(file, data):
                return await session.call_tool("read_image", dict(
                    path="/app/workspace/"+file, sha256=hashlib.sha256(data).hexdigest()))
            for ext, fmt in (("jpg","jpeg"), ("png","png"), ("gif","gif")):
                p = root / (name+"."+ext)
                Image.new("RGB",(48,32),"teal").save(p)
                data = p.read_bytes()
                reply = await call(p.name,data)
                assert not reply.isError, reply
                part, = reply.content
                assert part.type == "image" and part.mimeType == "image/"+fmt
                assert base64.b64decode(part.data) == data
                print(fmt, "MIME and bytes verified")
            assert (await call("../"+p.name, data)).isError
            assert (await call(p.name, b"wrong")).isError
            link = root/(name+".jpg")
            link.unlink()
            link.symlink_to(p)
            assert (await call(link.name,data)).isError
            link.unlink()
            link.write_bytes(data)
            assert (await call(link.name,data)).isError
            p.write_bytes(b"a"*(8*1024*1024+1))
            assert (await call(p.name,p.read_bytes())).isError
            print("Rejected traversal, wrong digest, symlink, mismatched type and oversize")


if __name__ == "__main__":
    asyncio.run(probe())
