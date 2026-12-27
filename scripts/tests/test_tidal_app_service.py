import base64
import importlib.util
import json
import os
import socket
from pathlib import Path
import tempfile
import threading
import time
import unittest
from concurrent.futures import Future
from datetime import datetime, timezone

SOURCE = Path(__file__).resolve().parents[2] / "internal/tidalapp/service.py"
spec = importlib.util.spec_from_file_location("tidal_app_service", SOURCE)
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


class FakeLogin:
    user_code = "X2Y7"
    verification_uri_complete = "https://link.tidal.com/X2Y7"
    expires_in = 120


class FakeSession:
    token_type = "Bearer"
    access_token = "SECRET-ACCESS"
    refresh_token = "SECRET-REFRESH"
    expiry_time = datetime(2026, 12, 31, tzinfo=timezone.utc)
    country_code = "DE"

    def __init__(self):
        self.future = Future()

    def login_oauth(self):
        return FakeLogin(), self.future

    def check_login(self):
        return True


class FakeAlbum:
    def __init__(self, ident, name, tracks, date):
        self.id, self.name, self.num_tracks, self.release_date = ident, name, tracks, date

    def image(self, size):
        return "https://example.invalid/cover.png"


class FakeArtist:
    def get_albums(self, limit=100, offset=0):
        data = [
            FakeAlbum("old", "Episode 1", 3, "2020-01-01"),
            FakeAlbum("new", "Episode 2", 4, "2021-01-01"),
        ]
        return data[offset:offset+limit]

    def get_ep_singles(self, limit=100, offset=0):
        data = [
            FakeAlbum("duplicate", "Episode 2", 4, "2021-01-01"),
            FakeAlbum("recent", "Episode 3", 4, "2022-01-01"),
        ]
        return data[offset:offset+limit]


class CatalogueSession(FakeSession):
    def artist(self, ident):
        assert ident == "artist1"
        return FakeArtist()


class BridgeTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.sessions = []
        def make():
            session = FakeSession()
            self.sessions.append(session)
            return session
        self.bridge = module.Bridge(Path(self.temp.name) / "session.json", make)

    def _complete(self, session):
        if not session.future.done():
            session.future.set_result(True)
        for _ in range(200):
            if self.bridge.status()["authenticated"]:
                break
            time.sleep(.005)

    def test_unauthenticated_search_rejected(self):
        with self.assertRaises(module.BridgeError) as error:
            self.bridge.artist_albums("artist1")
        self.assertEqual(error.exception.code, 401)

    def test_cancelled_device_code_never_authenticates(self):
        self.bridge.login_start()
        old = self.sessions[-1]
        self.bridge.cancel()
        old.future.set_result(True)
        time.sleep(.03)
        self.assertFalse(self.bridge.status()["authenticated"])
        self.assertFalse(self.bridge.state_file.exists())

    def test_outdated_device_code_cannot_override_newer_attempt(self):
        self.bridge.login_start()
        old = self.sessions[-1]
        self.bridge.login_start()
        new = self.sessions[-1]
        old.future.set_result(True)
        new.future.set_result(True)
        self._complete(new)
        self.assertTrue(self.bridge.status()["authenticated"])
        self.assertEqual(os.stat(self.bridge.state_file).st_mode & 0o777, 0o600)
        self.assertNotIn("SECRET-ACCESS", str(self.bridge.status()))
        self.bridge.logout()
        self.assertFalse(self.bridge.state_file.exists())

    def test_artist_deduplication_and_stable_range(self):
        self.bridge._session = CatalogueSession()
        result = self.bridge.artist_albums("artist1", from_pos=2, to_pos=3, excludes=("recent",))
        self.assertTrue(result["complete"])
        self.assertEqual(len(result["items"]), 3)
        self.assertEqual([item["position"] for item in result["items"]], [3, 2, 1])
        self.assertTrue(result["items"][0]["excluded"])
        self.assertFalse(result["items"][2]["in_range"])

    def test_invalid_ids_and_ranges(self):
        self.bridge._session = CatalogueSession()
        for ident in ("../session.json", "123/abc", "a b", ""):
            with self.assertRaises(module.BridgeError):
                self.bridge.artist_albums(ident)
        with self.assertRaises(module.BridgeError):
            self.bridge.artist_albums("artist1", 500, 501)
        with self.assertRaises(module.BridgeError):
            self.bridge.tracks("unknown", "id")

    def test_album_pagination_refuses_incomplete_500_record_limit(self):
        with self.assertRaises(module.BridgeError) as error:
            module._page(lambda limit, offset: list(range(limit)))
        self.assertEqual(error.exception.code, 409)


class FakePlaylist:
    def __init__(self, ident, name, owner):
        self.id, self.name, self.num_tracks = ident, name, 4
        self.creator = type('Owner', (), {'id': owner, 'name': 'TIDAL account'})()


class FakeFavorites:
    def __init__(self, repeat=False):
        self.calls = []
        self.repeat = repeat

    def get_playlists_count(self):
        return 2

    def playlists(self, limit=50, offset=0):
        self.calls.append((limit, offset))
        return [
            FakePlaylist('a', 'My list', 'owner'),
            FakePlaylist('a' if self.repeat else 'b', 'Saved list', 'other')
        ][offset:offset+limit]


class CatalogueAdvancedSession(FakeSession):
    def __init__(self, repeat=False):
        super().__init__()
        self.favorites = FakeFavorites(repeat)
        self.user = type('User', (), {'id': 'owner', 'favorites': self.favorites})()

    def album(self, ident):
        return FakeAlbum(ident, 'One album', 2, '2026-11-05')

    def playlist(self, ident):
        return FakePlaylist(ident, 'One playlist', 'owner')


class CatalogueParityTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.session = CatalogueAdvancedSession()
        self.bridge = module.Bridge(Path(self.temp.name) / 'tokens.json', lambda: self.session)
        self.bridge._session = self.session

    def test_my_playlists_uses_favorites_model_and_own_first(self):
        result = self.bridge.my_playlists()
        self.assertTrue(result['complete'])
        self.assertEqual([item['id'] for item in result['playlists']], ['a', 'b'])
        self.assertTrue(result['playlists'][0]['own'])
        self.assertEqual(self.session.favorites.calls, [(50, 0)])

    def test_incomplete_playlist_list_fails_closed(self):
        self.session.favorites.repeat = True
        with self.assertRaises(module.BridgeError) as error:
            self.bridge.my_playlists()
        self.assertEqual(error.exception.code, 502)

    def test_album_and_playlist_lookup_without_track_loading(self):
        self.assertEqual(self.bridge.item('album', '123')['name'], 'One album')
        self.assertEqual(self.bridge.item('playlist', 'abcd')['type'], 'playlist')
        for kind, ident in [('album', '../etc'), ('radio', '123'), ('playlist', 'bad/id')]:
            with self.assertRaises(module.BridgeError) as error:
                self.bridge.item(kind, ident)
            self.assertEqual(error.exception.code, 400)


class FavoriteLibraryTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.session = CatalogueAdvancedSession()
        self.bridge = module.Bridge(Path(self.temp.name) / "token.json", lambda: self.session)
        self.bridge._session = self.session
        class FakeSavedFavorites(FakeFavorites):
            def get_albums_count(self): return 2
            def get_artists_count(self): return 1
            def get_tracks_count(self): return 1
            def albums(self, limit=50, offset=0):
                return [FakeAlbum("123", "Album One", 8, "2021-01-01"),
                        FakeAlbum("234", "Album Two", 12, "2022-01-01")][offset:offset+limit]
            def artists(self, limit=50, offset=0):
                return [type("Artist",(),{"id":"567","name":"Artist"})()][offset:offset+limit]
            def tracks(self, limit=50, offset=0):
                return [type("Track",(),{"id":"345","name":"Track"})()][offset:offset+limit]
        self.session.favorites = FakeSavedFavorites()
        self.session.user.favorites = self.session.favorites

    def test_saved_library_all_kinds(self):
        for kind, expected in (
            ("albums", ["123", "234"]), ("artists", ["567"]),
            ("tracks", ["345"]), ("playlists", ["a", "b"]),
        ):
            result = self.bridge.favorites_list(kind)
            self.assertTrue(result["complete"])
            self.assertEqual(result["total"], len(expected))
            self.assertEqual([item["id"] for item in result["items"]], expected)

    def test_invalid_kind_and_truncated_library_rejected(self):
        for kind in ("../", "sessions", "tokens", "my_playlists"):
            with self.assertRaises(module.BridgeError) as error:
                self.bridge.favorites_list(kind)
            self.assertEqual(error.exception.code, 400)
        self.session.favorites.repeat=True
        with self.assertRaises(module.BridgeError) as error:
            self.bridge.favorites_list("playlists")
        self.assertEqual(error.exception.code, 502)

    def test_empty_saved_library_and_unauthenticated_session(self):
        self.session.favorites.get_albums_count=lambda: 0
        result=self.bridge.favorites_list("albums")
        self.assertEqual(result["items"],[])
        self.assertEqual(result["total"],0)
        self.bridge._session=None
        with self.assertRaises(module.BridgeError) as error:
            self.bridge.favorites_list("albums")
        self.assertEqual(error.exception.code,401)


class SessionRestoreRaceTests(unittest.TestCase):
    def test_old_restore_cannot_reauth_after_logout(self):
        started = threading.Event()
        release = threading.Event()
        class HeldSession(FakeSession):
            def load_oauth_session(self, *args):
                started.set()
                release.wait(2)
                return True
        with tempfile.TemporaryDirectory() as tmp:
            file = Path(tmp) / 'tokens.json'
            bridge = module.Bridge(file, HeldSession)
            file.write_text('{"token_type":"Bearer","access_token":"one","refresh_token":"two","expiry_time":"2026-12-01T10:00:00+00:00"}')
            worker = threading.Thread(target=bridge._restore_session)
            worker.start()
            self.assertTrue(started.wait(2))
            bridge.logout()
            release.set()
            worker.join(2)
            self.assertFalse(worker.is_alive())
            self.assertFalse(bridge.status()['authenticated'])
            self.assertFalse(file.exists())


URL = "https://sp-pr-cf.audio.tidal.com/track/abc?temporary=1"


def answer(urls=(URL,), protection="NONE", presentation="FULL", kind="application/vnd.tidal.bts"):
    manifest = {"urls": list(urls), "encryptionType": protection, "codecs": "mp4a.40.2"}
    return {"assetPresentation": presentation, "manifestMimeType": kind,
            "manifest": base64.b64encode(json.dumps(manifest).encode()).decode()}


class HTTPFailure(Exception):
    def __init__(self, status):
        super().__init__("https://api.tidal.com/?token=SECRET-ACCESS")
        self.response = type("Response", (), {"status_code": status})()


class AuthenticationError(Exception):
    """Named like the library's, which carries no response."""


class DirectStreamTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.bridge = module.Bridge(Path(self.temp.name) / "state.json", FakeSession)
        self.asked = []

    def link(self, result):
        test = self
        class Request:
            def request(self, method, path, params):
                test.asked.append((method, path, params))
                if isinstance(result, Exception):
                    raise result
                return type("Response", (), {"json": lambda self: result})()
        session = FakeSession()
        session.audio_quality = "HIGH"
        session.request = Request()
        self.bridge._session = session
        self.bridge._streams = {}

    def refused(self, ident="123"):
        with self.assertRaises(module.BridgeError) as error:
            self.bridge.stream_url(ident)
        return error.exception.code

    def test_stream_requires_sign_in(self):
        self.assertEqual(self.refused(), 401)

    def test_address_is_asked_once_for_check_and_player(self):
        self.link(answer())
        self.assertEqual(self.bridge.stream_url("123"), URL)
        self.assertEqual(self.bridge.stream_url("123"), URL)
        self.assertEqual(len(self.asked), 1)
        self.assertEqual(self.asked[0][1], "tracks/123/playbackinfopostpaywall")
        self.bridge.logout()
        self.assertEqual(self.refused(), 401)

    def test_excerpts_are_refused(self):
        for presentation in ("PREVIEW", "", None):
            self.link(answer(presentation=presentation))
            self.assertEqual(self.refused(), 403)

    def test_protected_and_segmented_streams_are_refused(self):
        for result in (answer(protection="OLD_AES"), answer(protection=""),
                       answer(kind="application/dash+xml"), answer(urls=()),
                       answer(urls=(URL, URL))):
            self.link(result)
            self.assertEqual(self.refused(), 409)
        self.link({"assetPresentation": "FULL", "manifestMimeType": "application/vnd.tidal.bts", "manifest": "%%"})
        self.assertEqual(self.refused(), 502)

    def test_foreign_hosts_are_refused(self):
        for url in ("https://tidal.com.attacker.test/audio", "http://sp-pr-cf.audio.tidal.com/audio",
                    "https://127.0.0.1/audio", "https://sp-pr-cf.audio.tidal.com:444/audio",
                    "https://user@audio.tidal.com/audio"):
            self.link(answer(urls=(url,)))
            self.assertEqual(self.refused(), 502)
        self.assertEqual(self.refused("../etc"), 400)

    def test_a_title_without_subscription_keeps_the_sign_in(self):
        for status in (401, 403):
            self.link(HTTPFailure(status))
            self.assertEqual(self.refused(), 403)
            self.assertTrue(self.bridge.status()["authenticated"])

    def test_an_ended_sign_in_is_reported_without_details(self):
        self.link(AuthenticationError("SECRET-REFRESH"))
        self.assertEqual(self.refused(), 401)
        status = self.bridge.status()
        self.assertFalse(status["authenticated"])
        self.assertEqual(status["last_error"], module.SIGN_IN_AGAIN)

    def test_failed_start_of_the_sign_in_reports_no_details(self):
        class Broken(FakeSession):
            def login_oauth(self):
                raise HTTPFailure(500)
        self.bridge._session_factory = Broken
        with self.assertRaises(module.BridgeError):
            self.bridge.login_start()
        self.assertNotIn("SECRET", str(self.bridge.status()))


class SocketTests(unittest.TestCase):
    def test_only_owner_and_group_reach_the_service(self):
        with tempfile.TemporaryDirectory() as tmp:
            bridge = module.Bridge(Path(tmp) / "state.json", FakeSession)
            path = Path(tmp) / "socket"
            server = module.open_server(path, bridge, os.getgid())
            self.addCleanup(server.server_close)
            threading.Thread(target=server.serve_forever, daemon=True).start()
            self.addCleanup(server.shutdown)
            self.assertEqual(path.stat().st_mode & 0o777, 0o660)
            for request, code in (("GET /status", 200), ("GET /stream/1", 401), ("POST /status", 404),
                                  ("GET /nothing", 404), ("POST /logout", 200)):
                with socket.socket(socket.AF_UNIX) as client:
                    client.connect(str(path))
                    client.sendall((request + " HTTP/1.0\r\n\r\n").encode())
                    reply = client.makefile("rb").read().decode()
                self.assertIn(" %d " % code, reply.splitlines()[0])


if __name__ == "__main__":
    unittest.main()
