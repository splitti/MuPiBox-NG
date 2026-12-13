#!/usr/bin/env python3
"""MuPiBox Audible browser-login bridge.

This helper intentionally lives outside the MuPiBox runtime. It uses the
third-party AGPL audible package only for the experimental provider PoC.
It never receives or stores the user's Amazon password.
"""

from __future__ import annotations

import argparse
import json
import os
import secrets
import sys
from pathlib import Path
from typing import Any

import audible

AUTH_NAME = "auth.json"
KEY_NAME = "auth.key"
PLAYBACK_STATE_NAME = "playback.json"
LIBRARY_RESPONSE_GROUPS = ",".join(
    [
        "contributors",
        "media",
        "product_attrs",
        "product_desc",
        "product_extended_attrs",
        "series",
        "is_finished",
        "listening_status",
        "percent_complete",
    ]
)


def emit(value: Any) -> None:
    print(json.dumps(value, ensure_ascii=False), flush=True)


def state_paths(root: Path) -> tuple[Path, Path]:
    return root / AUTH_NAME, root / KEY_NAME


def ensure_state(root: Path) -> None:
    root.mkdir(parents=True, exist_ok=True)
    os.chmod(root, 0o700)


def read_key(path: Path) -> str:
    if not path.exists():
        raise RuntimeError("Audible auth key is missing")
    return path.read_text(encoding="utf-8").strip()


def get_or_create_key(path: Path) -> str:
    if path.exists():
        return read_key(path)
    key = secrets.token_urlsafe(48)
    path.write_text(key, encoding="utf-8")
    os.chmod(path, 0o600)
    return key


def load_auth(root: Path) -> audible.Authenticator:
    auth_file, key_file = state_paths(root)
    if not auth_file.exists():
        raise RuntimeError("Audible account is not connected")
    return audible.Authenticator.from_file(auth_file, password=read_key(key_file))


LIBRARY_PAGE_SIZE = 1000


def library(client: audible.Client, limit: int = 100) -> list[dict[str, Any]]:
    """Return up to limit library items, newest purchase first.

    Audible pages the library at most 1000 items per request; larger
    libraries used to be cut off silently after the first page."""
    limit = max(limit, 1)
    size = min(limit, LIBRARY_PAGE_SIZE)
    items: list[dict[str, Any]] = []
    page = 1
    while len(items) < limit:
        response = client.get(
            path="library",
            params={
                "num_results": size,
                "page": page,
                "sort_by": "-PurchaseDate",
                "image_sizes": "500,900",
                "response_groups": LIBRARY_RESPONSE_GROUPS,
            },
        )
        batch = list(response.get("items") or [])
        items.extend(batch)
        if len(batch) < size:
            break
        page += 1
    return items[:limit]


def cover(book: dict[str, Any]) -> str:
    images = book.get("product_images") or {}
    if isinstance(images, str):
        return images
    if not isinstance(images, dict):
        return ""
    choices = []
    for k, v in images.items():
        if not v:
            continue
        try:
            size = int(str(k))
        except ValueError:
            size = 0
        choices.append((size, str(v)))
    return max(choices, default=(0, ""))[1]


def names(book: dict[str, Any], field: str) -> list[str]:
    result = []
    for item in book.get(field) or []:
        if isinstance(item, dict):
            name = item.get("name") or item.get("display_name")
            if name:
                result.append(str(name))
    return result


def normalized(book: dict[str, Any]) -> dict[str, Any]:
    listening = book.get("listening_status") or {}
    return {
        "asin": book.get("asin"),
        "title": book.get("title"),
        "authors": names(book, "authors"),
        "narrators": names(book, "narrators"),
        "cover": cover(book),
        "runtime_minutes": book.get("runtime_length_min"),
        "purchase_date": book.get("purchase_date"),
        "percent_complete": book.get("percent_complete"),
        "is_finished": book.get("is_finished"),
        "finished_at": listening.get("finished_at_timestamp") if isinstance(listening, dict) else None,
    }


def asin_batches(asins: list[str], max_items: int = 25, max_chars: int = 500):
    """Batch ASIN query values within Audible's <=500 character constraint."""
    batch: list[str] = []
    length = 0
    for raw in asins:
        asin = str(raw or "").strip()
        if not asin:
            continue
        added = len(asin) + (1 if batch else 0)
        if batch and (len(batch) >= max_items or length + added > max_chars):
            yield batch
            batch = []
            length = 0
            added = len(asin)
        if len(asin) > max_chars:
            continue
        batch.append(asin)
        length += added
    if batch:
        yield batch


def playback_state_path(root: Path) -> Path:
    return root / PLAYBACK_STATE_NAME


def load_playback_state(root: Path) -> dict[str, Any]:
    path = playback_state_path(root)
    if not path.exists():
        return {}
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except Exception:
        return {}
    return data if isinstance(data, dict) else {}


def save_playback_state(root: Path, data: dict[str, Any]) -> None:
    ensure_state(root)
    path = playback_state_path(root)
    tmp = path.with_suffix(".tmp")
    tmp.write_text(json.dumps(data, ensure_ascii=False), encoding="utf-8")
    os.chmod(tmp, 0o600)
    tmp.replace(path)
    os.chmod(path, 0o600)


def find_nested_value(value: Any, key: str) -> Any:
    if isinstance(value, dict):
        if key in value and value[key] not in (None, ""):
            return value[key]
        for child in value.values():
            found = find_nested_value(child, key)
            if found not in (None, ""):
                return found
    elif isinstance(value, list):
        for child in value:
            found = find_nested_value(child, key)
            if found not in (None, ""):
                return found
    return None


def request_playback_license(
    client: audible.Client, asin: str, quality: str = "High"
) -> dict[str, Any]:
    # Audible's own streaming entitlement flow can return a short-lived HLS
    # URL in content_license.license_response. We request only the streaming
    # format the MuPiBox player can consume directly; no downloaded AAX/AAXC
    # asset or voucher decryption is involved.
    return client.post(
        path=f"content/{asin}/licenserequest",
        body={
            "quality": quality,
            "response_groups": "content_reference,certificate,last_position_heard",
            "consumption_type": "Streaming",
            "supported_media_features": {
                "codecs": ["mp4a.40.2", "mp4a.40.42"],
                "drm_types": ["Hls"],
            },
            "spatial": False,
        },
    )


def playback_from_license(root: Path, asin: str, response: dict[str, Any]) -> dict[str, Any]:
    content_license = response.get("content_license") or {}
    status = str(content_license.get("status_code") or "")
    if status.lower() == "denied":
        reason = str(content_license.get("message") or "Audible license denied")
        return {"playable": False, "reason": reason, "status": status}

    metadata = content_license.get("content_metadata") or {}
    content_url = metadata.get("content_url") or {}
    reference = metadata.get("content_reference") or {}
    stream_url = str(content_license.get("license_response") or "")
    if not stream_url:
        if isinstance(content_url, dict):
            stream_url = str(
                content_url.get("streaming_url")
                or content_url.get("offline_url")
                or content_url.get("url")
                or ""
            )
        elif isinstance(content_url, str):
            stream_url = content_url

    content_format = str(reference.get("content_format") or "HLS")
    if not stream_url.startswith(("http://", "https://")):
        return {
            "playable": False,
            "reason": "Audible returned no playable HTTP(S) streaming URL",
            "status": status,
            "content_format": content_format,
        }

    acr = content_license.get("acr") or find_nested_value(response, "acr")
    state = load_playback_state(root)
    state[asin] = {
        "acr": str(acr or ""),
        "content_format": content_format,
        "updated_at": int(__import__("time").time()),
    }
    save_playback_state(root, state)

    last_position = find_nested_value(response, "last_position_heard")
    position_ms = 0
    if isinstance(last_position, dict):
        try:
            position_ms = int(last_position.get("position_ms") or 0)
        except (TypeError, ValueError):
            position_ms = 0

    return {
        "playable": True,
        "stream_url": stream_url,
        "content_format": content_format,
        "position_ms": position_ms,
        "acr_available": bool(acr),
        "status": status,
    }


def fetch_positions(client: audible.Client, asins: list[str]) -> dict[str, Any]:
    out: dict[str, Any] = {}
    for batch in asin_batches(asins):
        response = client.get(
            path="annotations/lastpositions",
            params={"asins": ",".join(batch)},
        )
        candidates = (
            response.get("asin_last_position_heard_annots")
            or response.get("items")
            or response.get("last_positions")
            or response.get("positions")
            or response.get("annotations")
            or []
        )
        if isinstance(candidates, dict):
            candidates = list(candidates.values())
        for item in candidates or []:
            if isinstance(item, dict):
                asin = item.get("asin") or item.get("product_id")
                if not asin:
                    continue
                value = item.get("last_position_heard") if isinstance(item.get("last_position_heard"), dict) else item
                status = str(value.get("status") or "")
                position = value.get("position_ms")
                if status.lower() == "doesnotexist" or position is None:
                    continue
                out[str(asin)] = {
                    "position_ms": int(position),
                    "last_updated": value.get("last_updated"),
                    "status": status,
                }
    return out


def cmd_status(args: argparse.Namespace) -> int:
    auth_file, key_file = state_paths(args.state_dir)
    emit(
        {
            "available": True,
            "version": getattr(audible, "__version__", "unknown"),
            "connected": auth_file.exists() and key_file.exists(),
            "marketplace": args.locale.upper(),
            "experimental": True,
            "playback_ready": True,
        }
    )
    return 0


def cmd_login(args: argparse.Namespace) -> int:
    ensure_state(args.state_dir)
    auth_file, key_file = state_paths(args.state_dir)

    def callback(login_url: str) -> str:
        emit({"login_url": login_url})
        line = sys.stdin.readline()
        if not line:
            raise RuntimeError("login callback was not supplied")
        payload = json.loads(line)
        callback_url = str(payload.get("callback_url") or "").strip()
        if not callback_url:
            raise RuntimeError("empty login callback URL")
        return callback_url

    auth = audible.Authenticator.from_login_external(
        locale=args.locale,
        login_url_callback=callback,
    )
    key = get_or_create_key(key_file)
    auth.to_file(auth_file, password=key, encryption="json")
    os.chmod(auth_file, 0o600)

    profile = {}
    try:
        profile = auth.user_profile()
    except Exception:
        profile = {}
    emit(
        {
            "connected": True,
            "name": profile.get("name") or "",
            "marketplace": args.locale.upper(),
        }
    )
    return 0


def cmd_probe(args: argparse.Namespace) -> int:
    auth = load_auth(args.state_dir)
    result: dict[str, Any] = {
        "connected": True,
        "marketplace": args.locale.upper(),
        "playback_ready": True,
    }
    with audible.Client(auth=auth) as client:
        books = library(client, args.limit)
        items = [normalized(book) for book in books]
        result["library_count"] = len(books)
        asins = [str(book.get("asin") or "") for book in books]
        positions = fetch_positions(client, [a for a in asins if a])
        for item in items:
            position = positions.get(str(item.get("asin") or ""))
            if position:
                item["position_ms"] = position.get("position_ms")
                item["last_updated"] = position.get("last_updated")
                item["position_status"] = position.get("status")
        result["items"] = items
        result["resume_count"] = sum(
            1 for item in items
            if int(item.get("position_ms") or 0) > 0 and not bool(item.get("is_finished"))
        )

        first = next((a for a in asins if a), "")
        if first:
            try:
                metadata = client.get(
                    path=f"content/{first}/metadata",
                    params={
                        "response_groups": "chapter_info,content_reference",
                        "chapter_titles_type": "Flat",
                        "quality": "Normal",
                    },
                )
                chapter_info = metadata.get("content_metadata", {}).get("chapter_info", {})
                chapters = chapter_info.get("chapters") or []
                result["chapter_probe"] = {
                    "asin": first,
                    "available": bool(chapter_info),
                    "count": len(chapters) if isinstance(chapters, list) else 0,
                }
            except Exception as exc:
                result["chapter_probe"] = {"asin": first, "available": False, "error": str(exc)}
    emit(result)
    return 0


def cmd_sync(args: argparse.Namespace) -> int:
    auth = load_auth(args.state_dir)
    result: dict[str, Any] = {
        "connected": True,
        "marketplace": args.locale.upper(),
        "items": [],
    }
    with audible.Client(auth=auth) as client:
        books = library(client, args.limit)
        asins = [str(book.get("asin") or "") for book in books if book.get("asin")]
        positions = fetch_positions(client, asins)
        for book in books:
            item = normalized(book)
            asin = str(item.get("asin") or "")
            position = positions.get(asin)
            if position:
                item["position_ms"] = position.get("position_ms")
                item["last_updated"] = position.get("last_updated")
                item["position_status"] = position.get("status")
            result["items"].append(item)
        result["library_count"] = len(books)
        result["resume_count"] = sum(
            1 for item in result["items"]
            if int(item.get("position_ms") or 0) > 0 and not bool(item.get("is_finished"))
        )
    emit(result)
    return 0


def cmd_positions(args: argparse.Namespace) -> int:
    """Last positions of the given ASINs only (one request per 25 ASINs),
    without the library listing: the cheap periodic cross-device sync."""
    auth = load_auth(args.state_dir)
    asins = [str(a or "").strip() for a in args.asins if str(a or "").strip()]
    result: dict[str, Any] = {"connected": True, "items": []}
    with audible.Client(auth=auth) as client:
        positions = fetch_positions(client, asins)
    for asin in asins:
        position = positions.get(asin)
        if position:
            result["items"].append({
                "asin": asin,
                "position_ms": position.get("position_ms"),
                "last_updated": position.get("last_updated"),
                "position_status": position.get("status"),
            })
    emit(result)
    return 0


def cmd_playback(args: argparse.Namespace) -> int:
    asin = str(args.asin or "").strip()
    if not asin:
        raise RuntimeError("ASIN is required")
    auth = load_auth(args.state_dir)
    with audible.Client(auth=auth) as client:
        response = request_playback_license(client, asin, args.quality)
    result = playback_from_license(args.state_dir, asin, response)
    emit(result)
    return 0


def cmd_position(args: argparse.Namespace) -> int:
    asin = str(args.asin or "").strip()
    if not asin:
        raise RuntimeError("ASIN is required")
    position_ms = max(0, int(args.position_ms))
    state = load_playback_state(args.state_dir)
    entry = state.get(asin) or {}
    acr = str(entry.get("acr") or "").strip()
    if not acr:
        # Refresh the authorized content license once so the exact Audible
        # ACR required by /lastpositions is available for this title.
        auth = load_auth(args.state_dir)
        with audible.Client(auth=auth) as client:
            response = request_playback_license(client, asin, args.quality)
            playback = playback_from_license(args.state_dir, asin, response)
            if not playback.get("playable"):
                emit(playback)
                return 2
        state = load_playback_state(args.state_dir)
        acr = str((state.get(asin) or {}).get("acr") or "").strip()
    if not acr:
        raise RuntimeError("Audible license did not provide an ACR for position sync")

    auth = load_auth(args.state_dir)
    with audible.Client(auth=auth) as client:
        response = client.put(
            path=f"lastpositions/{asin}",
            body={"acr": acr, "asin": asin, "position_ms": position_ms},
        )
    emit({
        "ok": True,
        "position_ms": position_ms,
        "response_type": type(response).__name__,
    })
    return 0


def cmd_logout(args: argparse.Namespace) -> int:
    auth_file, key_file = state_paths(args.state_dir)
    if auth_file.exists() and key_file.exists():
        try:
            auth = load_auth(args.state_dir)
            auth.deregister_device()
        except Exception as exc:
            emit({"connected": True, "error": f"deregister failed: {exc}"})
            return 2
    for path in (auth_file, key_file):
        try:
            path.unlink()
        except FileNotFoundError:
            pass
    emit({"connected": False})
    return 0


def parser() -> argparse.ArgumentParser:
    p = argparse.ArgumentParser()
    p.add_argument("--state-dir", type=Path, required=True)
    p.add_argument("--locale", default="de")
    s = p.add_subparsers(dest="command", required=True)
    s.add_parser("status").set_defaults(func=cmd_status)
    s.add_parser("login").set_defaults(func=cmd_login)
    probe = s.add_parser("probe")
    probe.add_argument("--limit", type=int, default=100)
    probe.set_defaults(func=cmd_probe)
    sync = s.add_parser("sync")
    sync.add_argument("--limit", type=int, default=1000)
    sync.set_defaults(func=cmd_sync)
    positions = s.add_parser("positions")
    positions.add_argument("asins", nargs="+")
    positions.set_defaults(func=cmd_positions)
    playback = s.add_parser("playback")
    playback.add_argument("asin")
    playback.add_argument("--quality", default="High", choices=("Normal", "High"))
    playback.set_defaults(func=cmd_playback)
    position = s.add_parser("position")
    position.add_argument("asin")
    position.add_argument("position_ms", type=int)
    position.add_argument("--quality", default="High", choices=("Normal", "High"))
    position.set_defaults(func=cmd_position)
    s.add_parser("logout").set_defaults(func=cmd_logout)
    return p


def main() -> int:
    args = parser().parse_args()
    try:
        return args.func(args)
    except Exception as exc:
        emit({"error": f"{type(exc).__name__}: {exc}"})
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
