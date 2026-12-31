"""Register a reviewed Sandrone image reader and sync one idle NOCA sandbox."""
import argparse
import json
from pathlib import Path
import subprocess


def configure(target, existing=False):
    if not target or target.startswith("-"):
        raise ValueError("Invalid sandbox ID")
    if not existing:
        reader = Path(__file__).with_name("sandrone_image.py").read_text(encoding="utf-8")
        subprocess.run([
            "noca", "mcp", "add", "sandrone", "--command", "python3",
            "--execution-host", "agent", "--summary",
            "Read Sandrone uploaded JPEG, PNG and GIF images using read_image "
            "with the attachment path and SHA-256. Returns original image pixels for native visual analysis.",
            "--", "-I", "-c", reader,
        ], check=True)
    subprocess.run(["noca", "sandbox", "mcp", "sync", target], check=True)
    result = subprocess.run([
        "noca", "-o", "json", "mcp", "check", "sandrone", "--sandbox", target,
        "--timeout", "60",
    ], check=True, stdout=subprocess.PIPE, text=True)
    catalog = json.loads(result.stdout)
    if catalog.get("server") != "sandrone" or catalog.get("tool_count") != 1 or catalog.get("transport") != "stdio":
        raise ValueError("Unexpected Sandrone MCP catalog")
    print("Sandrone MCP discovery passed. Test an image to verify inference.")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("sandbox")
    parser.add_argument("--existing", action="store_true", help="Sync an existing trusted registration")
    args = parser.parse_args()
    try:
        configure(args.sandbox, args.existing)
    except (OSError, ValueError, subprocess.CalledProcessError) as error:
        raise SystemExit(f"Image setup failed ({type(error).__name__}). Check noca mcp list before retrying.")
