"""TIDAL for the box, the way MuPiBox Classic does it.

Unofficial: signs in with the family's own account through python-tidal
("tidalapi"), which is not approved by TIDAL, at the family's own risk. Listens on a Unix socket for the
core alone. Decrypts nothing, downloads nothing and refuses excerpts.
"""
from __future__ import annotations

import base64
import grp
import json
import os
import re
import socketserver
import threading
import time
from concurrent.futures import Future
from datetime import datetime, timezone
from http.server import BaseHTTPRequestHandler
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

SIGN_IN_AGAIN = "TIDAL session expired; reconnect the account"
VALID_ID = re.compile(r"^[A-Za-z0-9_-]{1,120}$")


def _expired(error):
    """Whether TIDAL refused to renew the sign-in: only a new one helps."""
    return type(error).__name__ == "AuthenticationError"


class BridgeError(Exception):
    def __init__(self, code: int, message: str):
        super().__init__(message)
        self.code = code


def _http_status(error):
    # Only publish a numerical upstream HTTP status. Avoid leaking request
    # URLs, credentials, CDN signatures or error response bodies.
    response = getattr(error, "response", None)
    status = getattr(response, "status_code", None)
    return status if isinstance(status, int) else None


def _item(obj, kind):
    ident = getattr(obj, "id", None)
    title = getattr(obj, "name", None) or getattr(obj, "title", None) or ""
    cover = ""
    image = getattr(obj, "image", None)
    if not callable(image) and kind == "track":
        # Track artwork normally lives on the embedded album object.
        image = getattr(getattr(obj, "album", None), "image", None)
    if callable(image):
        try:
            cover = image(320) or ""
        except (TypeError, AttributeError, ValueError):
            pass
    duration = getattr(obj, "duration", 0) or 0
    try:
        duration_ms = round(float(duration) * 1000)
    except (ValueError, TypeError, OverflowError):
        duration_ms = 0
    if duration_ms < 0 or duration_ms > 24*60*60*1000:
        duration_ms = 0
    return {
        "id": str(ident or ""), "type": kind, "name": str(title),
        "artist": str(getattr(getattr(obj, "artist", None), "name", "") or ""),
        "cover": str(cover), "track_count": int(getattr(obj, "num_tracks", 0) or 0),
        "release_date": str(getattr(obj, "release_date", "") or ""),
        "duration_ms": duration_ms,
    }


def _page(fn, hard_limit=500):
    # Never silently accept a partial album list, which would change saved
    # artist ranges or reintroduce excluded albums.
    items = []
    for offset in range(0, hard_limit, 100):
        chunk = fn(limit=100, offset=offset)
        if not isinstance(chunk, (list, tuple)):
            raise BridgeError(502, "TIDAL returned an incomplete list")
        items.extend(chunk)
        if len(chunk) < 100:
            return items
    if len(items) == hard_limit:
        raise BridgeError(409, "Artist album list exceeds safe page limit")
    return items


class Bridge:
    def __init__(self, state_file, session_factory=None):
        self.state_file = Path(state_file)
        self._session_factory = session_factory
        self._lock = threading.RLock()
        self._attempt = 0
        self._pending = None
        self._session = None
        self._last_error = ""
        self._streams = {}
        if not self._restore_session() and self.state_file.exists():
            threading.Thread(target=self._retry_restore, args=(self._attempt,),
                             name="tidal-session-retry", daemon=True).start()

    def _new_session(self):
        if self._session_factory is not None:
            return self._session_factory()
        import tidalapi
        session = tidalapi.Session()
        session.audio_quality = tidalapi.Quality.low_320k
        request_session = session.request_session
        original = request_session.request
        def bounded(method, url, **kwargs):
            kwargs.setdefault("timeout", (10, 30))
            return original(method, url, **kwargs)
        request_session.request = bounded
        return session

    def _restore_session(self):
        """Restore a local token without letting an outdated request undo logout.

        A saved TIDAL login may fail when the service starts before Wi-Fi.
        Classic retried in that case; preserve the same behaviour in NG.
        """
        with self._lock:
            attempt = self._attempt
            if self._session is not None or not self.state_file.exists():
                return True
        try:
            raw = json.loads(self.state_file.read_text())
            session = self._new_session()
            expires = datetime.fromisoformat(raw["expiry_time"])
            try:
                loaded = session.load_oauth_session(
                    raw["token_type"], raw["access_token"],
                    raw["refresh_token"], expires
                )
            except Exception as error:
                # An access token can be rejected before its recorded expiry.
                # Refresh it through ordinary OAuth once, without bypasses.
                if _http_status(error) != 401:
                    raise
                loaded = False
            if not loaded:
                if not raw.get("refresh_token") or not session.token_refresh(raw["refresh_token"]):
                    raise ValueError("TIDAL session was not restored")
                if not session.load_oauth_session(
                    session.token_type, session.access_token,
                    raw["refresh_token"], session.expiry_time
                ):
                    raise ValueError("Refreshed TIDAL session was rejected")
            with self._lock:
                if attempt != self._attempt or self._session is not None:
                    return False
                self._session = session
                self._last_error = ""
                self._persist_if_changed(session)
                return True
        except Exception as error:
            with self._lock:
                if attempt == self._attempt:
                    self._last_error = SIGN_IN_AGAIN if _expired(error) else "Could not restore TIDAL session"
            # Asking again does not bring an ended sign-in back.
            return _expired(error)

    def _retry_restore(self, attempt):
        # No local UI request is held while waiting for the internet.
        delay = 15
        while True:
            time.sleep(delay)
            with self._lock:
                if attempt != self._attempt or self._session is not None or not self.state_file.exists():
                    return
            if self._restore_session():
                return
            delay = min(300, delay * 2)

    def _persist_if_changed(self, session):
        data = {
            "token_type": session.token_type,
            "access_token": session.access_token,
            "refresh_token": session.refresh_token,
            "expiry_time": session.expiry_time.isoformat(),
        }
        serialized = json.dumps(data, separators=(",", ":"))
        if self.state_file.exists() and self.state_file.read_text() == serialized:
            return
        self.state_file.parent.mkdir(parents=True, exist_ok=True)
        tmp = self.state_file.with_name(self.state_file.name + ".new")
        try:
            fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
            with os.fdopen(fd, "w") as out:
                out.write(serialized)
                out.flush()
                os.fsync(out.fileno())
            os.replace(tmp, self.state_file)
            os.chmod(self.state_file, 0o600)
        finally:
            tmp.unlink(missing_ok=True)

    def status(self):
        with self._lock:
            pending = self._pending
            return {
                "authenticated": self._session is not None,
                "country": str(getattr(self._session, "country_code", "") or ""),
                "login": dict(pending) if pending else None,
                "last_error": self._last_error,
            }

    def login_start(self):
        # Reserve attempt *before* any network request or thread starts.
        with self._lock:
            self._attempt += 1
            attempt = self._attempt
            self._pending = None
            self._last_error = ""
        session = self._new_session()
        try:
            login, future = session.login_oauth()
        except Exception as err:
            with self._lock:
                if self._attempt == attempt:
                    # The library's own text may carry request details.
                    self._last_error = "Could not start TIDAL authorization"
            raise BridgeError(502, "Could not start TIDAL authorization") from err
        data = {
            "code": str(getattr(login, "user_code", "")),
            "url": str(getattr(login, "verification_uri_complete", "")
                       or getattr(login, "verification_uri", "https://link.tidal.com")),
            "remaining_seconds": int(getattr(login, "expires_in", 300) or 300),
        }
        # tidalapi 0.8.11 sometimes returns link.tidal.com without a scheme.
        if data["url"].startswith("link.tidal.com/"):
            data["url"] = "https://" + data["url"]
        if not data["url"].startswith("https://link.tidal.com/"):
            raise BridgeError(502, "Invalid TIDAL verification URL")
        with self._lock:
            if attempt != self._attempt:
                raise BridgeError(409, "Login was cancelled")
            self._pending = data
        thread = threading.Thread(
            target=self._await_login, args=(attempt, session, future),
            name="tidal-login", daemon=True
        )
        thread.start()
        return data

    def _await_login(self, attempt, session, future: Future):
        try:
            future.result(timeout=360)
            if not session.check_login():
                raise RuntimeError("TIDAL did not confirm authentication")
            with self._lock:
                if attempt != self._attempt:
                    return
                self._session = session
                self._pending = None
                self._persist_if_changed(session)
        except Exception:
            with self._lock:
                if attempt == self._attempt:
                    self._pending = None
                    self._last_error = "TIDAL authorization failed or expired"

    def cancel(self):
        with self._lock:
            self._attempt += 1
            self._pending = None

    def logout(self):
        with self._lock:
            self._attempt += 1
            self._pending = None
            self._session = None
            self._last_error = ""
            self._streams = {}
            self.state_file.unlink(missing_ok=True)

    def _call(self, fn, stream=False):
        with self._lock:
            session = self._session
        if session is None:
            raise BridgeError(401, "TIDAL account is not linked")
        try:
            result = fn(session)
            with self._lock:
                if session is self._session:
                    self._persist_if_changed(session)
            return result
        except BridgeError:
            raise
        except Exception as err:
            code = _http_status(err)
            if stream and code in (401, 403) and not _expired(err):
                # TIDAL answers 401 as well when the subscription does not
                # cover a title. That says nothing about the sign-in.
                raise BridgeError(403, "TIDAL does not play this title for the account") from err
            if code == 401 or _expired(err):
                with self._lock:
                    if self._session is session:
                        self._session = None
                        self._last_error = SIGN_IN_AGAIN
                raise BridgeError(401, SIGN_IN_AGAIN) from err
            if code == 403:
                raise BridgeError(403, "TIDAL denied access to this content") from err
            if code == 404:
                raise BridgeError(404, "This content is unavailable on TIDAL") from err
            if code == 429:
                raise BridgeError(429, "TIDAL rate limit reached; retry later") from err
            raise BridgeError(502, "TIDAL is unavailable") from err

    def search(self, q):
        q = q.strip()
        if len(q) < 2 or len(q) > 150:
            raise BridgeError(400, "Query must be 2..150 characters")
        def fetch(session):
            import tidalapi
            found = session.search(q, models=[
                tidalapi.Album, tidalapi.Artist, tidalapi.Playlist
            ], limit=30)
            return {
                kind: [_item(item, kind[:-1]) for item in found.get(kind, [])]
                for kind in ("albums", "artists", "playlists")
            }
        return self._call(fetch)

    def my_playlists(self):
        """Browse own and saved playlists via the supported Favorites model.

        Avoid interpreting the private v2 JSON layout directly and never
        silently truncate a result.
        """
        def fetch(session):
            account = getattr(session, "user", None)
            if account is None:
                raise BridgeError(401, "TIDAL account not authenticated")
            favorites = account.favorites
            count = int(favorites.get_playlists_count())
            if count < 0 or count > 1000:
                raise BridgeError(409, "TIDAL playlist count exceeds safe limit")
            unique = {}
            for offset in range(0, max(1, count), 50):
                chunk = favorites.playlists(limit=50, offset=offset)
                if not isinstance(chunk, (list, tuple)):
                    raise BridgeError(502, "TIDAL returned an invalid playlist page")
                for item in chunk:
                    ident = str(getattr(item, "id", "") or "")
                    if not VALID_ID.fullmatch(ident):
                        continue
                    info = _item(item, "playlist")
                    own_id = str(getattr(account, "id", "") or "")
                    creator_id = str(getattr(getattr(item, "creator", None), "id", "") or "")
                    info["own"] = bool(own_id) and own_id == creator_id
                    unique[ident] = info
                if offset + len(chunk) >= count:
                    break
                if not chunk:
                    raise BridgeError(502, "TIDAL returned a truncated playlist list")
            if len(unique) < count:
                raise BridgeError(502, "TIDAL playlist listing is incomplete")
            return {"playlists": sorted(unique.values(), key=lambda x: not x["own"]),
                    "complete": True}
        return self._call(fetch)

    def favorites_list(self, kind):
        """Browse only the signed-in account's own saved TIDAL items.

        This is deliberately separate from the global search and requires an
        authenticated session. All pages must be complete; partial results
        would make the box show a misleadingly truncated personal library.
        """
        if kind not in ("albums", "artists", "playlists", "tracks"):
            raise BridgeError(400, "Invalid TIDAL favorites kind")
        def fetch(session):
            account = getattr(session, "user", None)
            if account is None:
                raise BridgeError(401, "TIDAL account not authenticated")
            favorites = account.favorites
            count = int(getattr(favorites, "get_" + kind + "_count")())
            if count < 0 or count > 1000:
                raise BridgeError(409, "TIDAL favorites count exceeds safe limit")
            result = []
            seen = set()
            for offset in range(0, count, 50):
                chunk = getattr(favorites, kind)(limit=min(50,count-offset), offset=offset)
                if not isinstance(chunk, (list, tuple)) or not chunk:
                    raise BridgeError(502, "TIDAL returned an incomplete favorites page")
                for item in chunk:
                    ident = str(getattr(item, "id", "") or "")
                    if not VALID_ID.fullmatch(ident) or ident in seen:
                        raise BridgeError(502, "TIDAL returned an invalid or duplicate favorite")
                    seen.add(ident)
                    result.append(_item(item, kind[:-1]))
                if len(chunk) < min(50, count-offset):
                    raise BridgeError(502, "TIDAL returned a truncated favorites page")
            if len(result) != count:
                raise BridgeError(502, "TIDAL favorites listing is incomplete")
            return {"items": result, "complete": True, "total": count}
        return self._call(fetch)

    def item(self, kind, item_id):
        if kind not in ("album", "playlist") or not VALID_ID.fullmatch(item_id):
            raise BridgeError(400, "Invalid TIDAL item")
        def fetch(session):
            obj = session.album(item_id) if kind == "album" else session.playlist(item_id)
            return _item(obj, kind)
        return self._call(fetch)

    def artist(self, artist_id):
        if not re.fullmatch(r"[0-9]{1,15}", artist_id):
            raise BridgeError(400, "Invalid TIDAL artist ID")
        return self._call(lambda session: _item(session.artist(artist_id), "artist"))

    def artist_albums(self, artist_id, from_pos=1, to_pos=500, excludes=()):
        if not VALID_ID.fullmatch(artist_id):
            raise BridgeError(400, "Invalid artist id")
        if not (1 <= from_pos <= to_pos <= 500):
            raise BridgeError(400, "Invalid artist range")
        exclusions = set(excludes)
        def fetch(session):
            artist = session.artist(artist_id)
            # Both lists are required: a partial response would corrupt
            # ordinal ranges saved in navigation.
            def both():
                return _page(artist.get_albums) + _page(artist.get_ep_singles)
            try:
                albums = both()
            except Exception:
                albums = both()  # one complete retry, never cache partial
            unique = {}
            for album in albums:
                obj = _item(album, "album")
                key = (obj["name"].casefold(), obj["track_count"])
                old = unique.get(key)
                if old is None or obj["release_date"] > old["release_date"]:
                    unique[key] = obj
            ordered = sorted(unique.values(), key=lambda o: (o["release_date"], o["id"]))
            for pos, album in enumerate(ordered, 1):
                album["position"] = pos
                album["excluded"] = album["id"] in exclusions
                album["in_range"] = from_pos <= pos <= to_pos
            return {"items": list(reversed(ordered)), "complete": True}
        return self._call(fetch)

    def track(self, track_id):
        if not re.fullmatch(r"[0-9]{1,15}", track_id):
            raise BridgeError(400, "Invalid TIDAL track ID")
        def fetch(session):
            return _item(session.track(track_id), "track")
        return self._call(fetch)

    def stream_url(self, track_id):
        if not re.fullmatch(r"[0-9]{1,15}", track_id):
            raise BridgeError(400, "Invalid TIDAL track ID")
        def fetch(session):
            # Asked directly: the library neither passes on whether TIDAL only
            # offers an excerpt nor checks segmented streams for encryption.
            answer = session.request.request(
                "GET", "tracks/%s/playbackinfopostpaywall" % track_id,
                {"playbackmode": "STREAM", "audioquality": session.audio_quality,
                 "assetpresentation": "FULL"}).json()
            if answer.get("assetPresentation") != "FULL":
                raise BridgeError(403, "TIDAL offers only an excerpt of this title")
            if answer.get("manifestMimeType") != "application/vnd.tidal.bts":
                raise BridgeError(409, "Segmented or protected audio is not supported")
            try:
                manifest = json.loads(base64.b64decode(answer["manifest"], validate=True))
                protection, urls = manifest["encryptionType"], manifest["urls"]
            except (KeyError, TypeError, ValueError) as error:
                raise BridgeError(502, "TIDAL returned an invalid stream") from error
            if protection != "NONE":
                raise BridgeError(409, "Protected TIDAL stream not supported")
            if not isinstance(urls, list) or len(urls) != 1:
                raise BridgeError(409, "Segmented or protected audio is not supported")
            stream_url = str(urls[0])
            parsed = urlsplit(stream_url)
            host = (parsed.hostname or "").lower()
            if (parsed.scheme != "https" or parsed.username is not None
                    or parsed.password is not None or parsed.port not in (None, 443)
                    or (host != "tidal.com" and not host.endswith(".tidal.com"))):
                raise BridgeError(502, "TIDAL returned an untrusted streaming host")
            if len(stream_url) > 8192:
                raise BridgeError(502, "Streaming URL too long")
            return stream_url
        # The core asks before it starts a title, the player right after that.
        now = time.monotonic()
        with self._lock:
            known = self._streams.get(track_id)
        if known and now - known[1] < 60:
            return known[0]
        url = self._call(fetch, stream=True)
        with self._lock:
            self._streams = {track_id: (url, now)}
        return url

    def tracks(self, kind, item_id):
        if kind not in ("album", "playlist") or not VALID_ID.fullmatch(item_id):
            raise BridgeError(400, "Invalid track list")
        def fetch(session):
            item = session.album(item_id) if kind == "album" else session.playlist(item_id)
            tracks = _page(item.tracks)
            return {"items": [_item(track, "track") for track in tracks],
                    "complete": True}
        return self._call(fetch)


class Handler(BaseHTTPRequestHandler):
    service: Bridge = None

    def log_message(self, fmt, *args):
        # Never log request URLs (including queries) or session information.
        pass

    def _answer(self, status, body):
        data = json.dumps(body, ensure_ascii=False).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Cache-Control", "no-store")
        self.send_header("X-Content-Type-Options", "nosniff")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def _handle(self):
        path = urlsplit(self.path)
        parts = [p for p in path.path.split("/") if p]
        query = parse_qs(path.query)
        svc = self.service
        if self.command == "GET" and parts == ["status"]:
            return svc.status()
        if self.command == "POST":
            if parts == ["login", "start"]:
                return svc.login_start()
            if parts == ["login", "cancel"]:
                svc.cancel()
                return svc.status()
            if parts == ["logout"]:
                svc.logout()
                return svc.status()
        if self.command == "GET":
            if parts == ["search"]:
                return svc.search(query.get("q", [""])[0])
            if len(parts) == 2 and parts[0] == "artist":
                return svc.artist(parts[1])
            if len(parts) == 3 and parts[0] == "artist" and parts[2] == "albums":
                return svc.artist_albums(
                    parts[1], int(query.get("from", ["1"])[0]),
                    int(query.get("to", ["500"])[0]),
                    query.get("exclude", [""])[0].split(",") if query.get("exclude") else ()
                )
            if parts == ["mine"]:
                return svc.my_playlists()
            if parts == ["favorites"]:
                return svc.favorites_list(query.get("kind", [""])[0])
            if parts == ["item"]:
                return svc.item(query.get("kind", [""])[0], query.get("id", [""])[0])
            if parts == ["tracks"]:
                return svc.tracks(query.get("kind", [""])[0], query.get("id", [""])[0])
            if len(parts) == 2 and parts[0] == "track":
                return svc.track(parts[1])
            if len(parts) == 2 and parts[0] == "stream":
                return {"url": svc.stream_url(parts[1])}
        raise BridgeError(404, "Unknown local TIDAL endpoint")

    def do_GET(self):
        self._serve()

    def do_POST(self):
        if int(self.headers.get("Content-Length", "0") or 0) > 0:
            self._answer(400, {"error": "No request body expected"})
            return
        self._serve()

    def _serve(self):
        try:
            self._answer(200, self._handle())
        except BridgeError as err:
            self._answer(err.code, {"error": str(err)})
        except (TypeError, ValueError, OverflowError):
            self._answer(400, {"error": "Invalid request parameters"})
        except Exception:
            self._answer(502, {"error": "TIDAL bridge request failed"})


class Server(socketserver.ThreadingMixIn, socketserver.UnixStreamServer):
    daemon_threads = True


def open_server(path, bridge, group=None):
    """Only the owner and the group of the core may connect."""
    class LocalHandler(Handler):
        service = bridge
    path = Path(path)
    path.unlink(missing_ok=True)
    before = os.umask(0o177)
    try:
        server = Server(str(path), LocalHandler)
    finally:
        os.umask(before)
    if group is not None:
        os.chown(path.parent, -1, group)
        os.chown(path, -1, group)
    os.chmod(path, 0o660)
    return server


def main():
    bridge = Bridge(Path(os.environ["STATE_DIRECTORY"]) / "session.json")
    open_server(Path(os.environ["RUNTIME_DIRECTORY"]) / "socket", bridge,
                grp.getgrnam("mupibox").gr_gid).serve_forever()


if __name__ == "__main__":
    main()
