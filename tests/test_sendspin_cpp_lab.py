import importlib.util
from pathlib import Path
import unittest
import tempfile
import os

P = Path(__file__).resolve().parents[1] / "scripts/run-sendspin-cpp-lab.py"
spec = importlib.util.spec_from_file_location("cpp_lab", P)
mod = importlib.util.module_from_spec(spec)
spec.loader.exec_module(mod)

class CppLabTest(unittest.TestCase):
    def settings(self):
        return {"services":{"sendspin":{"enabled":True,"engine":"cpp","preferred_codec":"pcm","buffer_ms":150}},
                "providers":{"music_assistant":{"enabled":True,"server_url":"http://ma.example.test:8095"}},
                "audio":{"max_volume":60,"device":"alsa/dmix:CARD=MAX98357A,DEV=0"},"output":{"target_id":"local"}}
    def test_secure_release_command(self):
        args, cap = mod.config_args(self.settings(), Path("/run/test"), Path("/var/lib/test"))
        self.assertEqual(args[args.index("--output")+1], "pipewire:mupibox_audio_bus")
        self.assertEqual(args[args.index("--server")+1], "ws://ma.example.test:8927/sendspin")
        self.assertEqual(cap,60)
        self.assertIn("--no-mdns",args)
        for flag in ("--allow-unpaired","--fixed-volume","--pairing-token-endpoint","--input","--pairing-code"):
            self.assertNotIn(flag,args)
    def test_startup_mute_preserves_identity(self):
        with tempfile.TemporaryDirectory() as d:
            root=Path(d); p=root/"state"
            p.write_bytes(b"# synthetic state\nblob-synthetic = abcdef\nvolume = 99\nmuted = false\n")
            p.chmod(0o600)
            mod.reset_startup_level(root)
            self.assertEqual(p.read_bytes(),b"# synthetic state\nblob-synthetic = abcdef\nvolume = 0\nmuted = true\n")
            self.assertEqual(p.stat().st_mode & 0o777,0o600)
            p.unlink()
            p.symlink_to(root/"other")
            with self.assertRaises(OSError):mod.reset_startup_level(root)
    def test_direct_endpoint_only(self):
        self.assertEqual(mod.sendspin_endpoint("http://[fd00::1]:8095"),"ws://[fd00::1]:8927/sendspin")
        for url in ("file:///tmp/x","http://demo-user:demo-password@ma.local","http://ma.local/proxy","http://ma.local/?secret=1","http://","http://224.0.0.1","http://0.0.0.0"):
            with self.assertRaises((RuntimeError,ValueError)):
                mod.sendspin_endpoint(url)
    def test_only_explicit_local_output(self):
        for target in ("local-headphones","bluetooth:dummy","ma:remote"):
            s=self.settings()
            s["output"]["target_id"]=target
            with self.assertRaises(RuntimeError):mod.config_args(s,Path("/run/test"),Path("/var/lib/test"))
        for device in ("","auto","pipewire/mupibox_audio_bus","invalid-CARD=x"):
            s=self.settings();s["audio"]["device"]=device
            with self.assertRaises(RuntimeError):mod.config_args(s,Path("/run/test"),Path("/var/lib/test"))
        s=self.settings();s["audio"]["device"]="";s["mupihat"]={"audio_enabled":True}
        self.assertEqual(mod.config_args(s,Path("/run/test"),Path("/var/lib/test"))[1],60)
    def test_invalid_buffer_and_mode(self):
        s=self.settings()
        s["services"]["sendspin"]["buffer_ms"]=2001
        with self.assertRaises(RuntimeError):mod.config_args(s,Path("/run/test"),Path("/var/lib/test"))
        s=self.settings()
        s["services"]["sendspin"]["engine"]="go"
        with self.assertRaises(RuntimeError):mod.config_args(s,Path("/run/test"),Path("/var/lib/test"))

if __name__=="__main__":
    unittest.main()
