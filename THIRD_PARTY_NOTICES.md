# Third-Party Notices

This file lists components MuPiBox-NG depends on that are **not** covered by
the PolyForm Noncommercial License 1.0.0 (see `LICENSE`/`NOTICE`). The
project license does not relicense any of the components below; each keeps
its own upstream license. Grouped by how MuPiBox actually distributes it,
since that is what determines the applicable obligations -- not everything
present on a developer machine.

## A. Bundled in the MuPiBox artifact

Compiled directly into the `mupibox` / `mupibox-system-agent` binaries, or
shipped as static asset files.

| Component | Version | Purpose | License | Source |
| --- | --- | --- | --- | --- |
| github.com/mattn/go-sqlite3 | v1.14.55 | SQLite database driver (CGO) | MIT | github.com/mattn/go-sqlite3 |
| github.com/coder/websocket | v1.8.16 | WebSocket client (Spotify/admin) | ISC | github.com/coder/websocket |
| github.com/skip2/go-qrcode | v0.0.0-20200617195104-da1b6568686e | QR code generation for the on-device admin link | MIT | github.com/skip2/go-qrcode |
| golang.org/x/sys | v0.51.0 | low-level syscalls | BSD-3-Clause | golang.org/x/sys |
| github.com/grandcat/zeroconf | v1.0.0 | mDNS/Zeroconf announcement for Home Assistant discovery | MIT | github.com/grandcat/zeroconf |
| github.com/miekg/dns | v1.1.27 | DNS message handling (via zeroconf) | BSD-3-Clause | github.com/miekg/dns |
| github.com/cenkalti/backoff | v2.2.1+incompatible | retry backoff (via zeroconf) | MIT | github.com/cenkalti/backoff |
| golang.org/x/net | v0.65.0 | IPv4/IPv6 multicast sockets (via zeroconf) | BSD-3-Clause | golang.org/x/net |
| golang.org/x/crypto | v0.62.0 | HKDF for remote app encryption, ed25519 (via miekg/dns) | BSD-3-Clause | golang.org/x/crypto |
| Sendspin player (MuPiBox variant) | v1.8.2-mupibox.7 | Music Assistant playback, separate process; downstream cubic volume curve, volume reports including 0 and monotonic synchronization | Apache-2.0; linked module licenses in `LICENSES/sendspin-dependencies.txt` | github.com/Sendspin/sendspin-go, pinned commit 830294f67f2a19607a7cdab0e11a3a3f71bd2749; patches in `patches/sendspin-v1.8.2-mupibox-volume.patch`, `patches/sendspin-v1.8.2-mupibox-clock.patch` and `patches/sendspin-v1.8.2-mupibox-discovery.patch`, `patches/sendspin-v1.8.2-mupibox-dependencies.patch`, `patches/sendspin-v1.8.2-mupibox-idle.patch`, `patches/sendspin-v1.8.2-mupibox-order.patch` (included under LICENSES in device packages) |
| github.com/eclipse/paho.mqtt.golang | v1.5.2 | MQTT client | EPL-2.0 OR EDL-1.0 | github.com/eclipse/paho.mqtt.golang (LICENSES/paho-mqtt-*.txt) |
| github.com/gorilla/websocket | v1.5.3 | MQTT WebSocket dependency | BSD-2-Clause | github.com/gorilla/websocket (LICENSES/gorilla-websocket.txt) |
| golang.org/x/sync | v0.19.0 | MQTT synchronization | BSD-3-Clause | golang.org/x/sync (LICENSES/go-x-sync.txt) |
| Optional Sendspin C++ receiver | v1.0.1-mupibox.2 | Separate process for encrypted Music Assistant playback | Apache-2.0, with upstream dependency terms | LICENSES/sendspin-cpp-dependencies.txt; patches/ and scripts/build-sendspin-cpp-bookworm.sh |
| lego, in the separate program `mupibox-acme` | v5.10.3 | Optional Let's Encrypt certificate over DNS-01; runs only while the feature is switched on | MIT; linked modules under MIT, BSD, Apache-2.0 and MPL-2.0 (hashicorp/go-retryablehttp, hashicorp/go-cleanhttp, nrdcg/desec), all unmodified, texts and source locations in `LICENSES/mupibox-acme-dependencies.txt` | github.com/go-acme/lego |
| Go standard library and runtime | toolchain used for the release build | compiled into every MuPiBox binary | BSD-3-Clause (same text as golang.org/x/sys) | go.dev |
| Press Start 2P font | — | retro theme UI font (`ui/qtquick/assets/PressStart2P-Regular.ttf`) | SIL Open Font License 1.1 | scripts/press-start-2p.txt |
| wterm DOM renderer + Ghostty/WASM VT core | 0.5.5 | On-demand browser shell renderer (webui/static/admin/vendor/wterm), bundled from @wterm/dom, @wterm/core and @wterm/ghostty | Apache-2.0 | github.com/vercel-labs/wterm (LICENSES/wterm-apache-2.0.txt) |
| Ghostty terminal engine | libghostty binary used by wterm 0.5.5 | Browser-only VT/WASM engine | MIT | github.com/ghostty-org/ghostty (LICENSES/ghostty-mit.txt) |
| IBM Plex Mono font | regular | Classic browser-terminal typeface (webui/static/admin/fonts/IBMPlexMono-Regular.ttf) | SIL Open Font License 1.1 | google/fonts ofl/ibmplexmono (LICENSES/font-ibmplexmono.txt) |
| Noto Sans Mono font | regular | Bundled browser terminal typeface (`webui/static/admin/fonts/NotoSansMono-Regular.ttf`, unmodified) | SIL Open Font License 1.1 | github.com/notofonts/noto-fonts (`LICENSES/font-notosansmono.txt`) |
| Silkscreen font | — | Block World theme UI font (`ui/qtquick/assets/fonts/Silkscreen-Regular.ttf`, `webui/static/admin/fonts/Silkscreen-Regular.woff2`; unmodified, format-converted for web) | SIL Open Font License 1.1 | github.com/googlefonts/silkscreen (`LICENSES/font-silkscreen.txt`) |
| DejaVu Sans Mono (bitmap) | 2.37 | Text on the small OLED display (`internal/oled/font-*.bin`, rendered to pixels by `scripts/build-oled-font.py`) | Bitstream Vera licence; DejaVu changes public domain | dejavu-fonts.github.io (`LICENSES/font-dejavu.txt`) |
| Sniglet font | — | MuPi Kids theme UI font (`ui/qtquick/assets/fonts/Sniglet-Regular.ttf`, `webui/static/admin/fonts/Sniglet-Regular.woff2`; unmodified, format-converted for web) | SIL Open Font License 1.1 | github.com/google/fonts/tree/main/ofl/sniglet (`LICENSES/font-sniglet.txt`) |
| Chakra Petch font | — | Space Explorer theme UI font (`ui/qtquick/assets/fonts/ChakraPetch-Medium.ttf`, `webui/static/admin/fonts/ChakraPetch-Medium.woff2`; unmodified, format-converted for web) | SIL Open Font License 1.1 | github.com/m4rc1e/Chakra-Petch (`LICENSES/font-chakrapetch.txt`) |
| Marcellus font | — | Magic theme UI font (`ui/qtquick/assets/fonts/Marcellus-Regular.ttf`, `webui/static/admin/fonts/Marcellus-Regular.woff2`; unmodified, format-converted for web) | SIL Open Font License 1.1 | github.com/google/fonts/tree/main/ofl/marcellus (`LICENSES/font-marcellus.txt`) |
| Kalam font | — | Dino Jungle theme UI font (`ui/qtquick/assets/fonts/Kalam-Bold.ttf`, `webui/static/admin/fonts/Kalam-Bold.woff2`; unmodified, format-converted for web) | SIL Open Font License 1.1 | github.com/google/fonts/tree/main/ofl/kalam (`LICENSES/font-kalam.txt`) |
| Audiowide font | — | Neon Arcade theme UI font (`ui/qtquick/assets/fonts/Audiowide-Regular.ttf`, `webui/static/admin/fonts/Audiowide-Regular.woff2`; unmodified, format-converted for web) | SIL Open Font License 1.1 | github.com/google/fonts/tree/main/ofl/audiowide (`LICENSES/font-audiowide.txt`) |
| Patrick Hand font | — | Dreamy Pastel theme UI font (`ui/qtquick/assets/fonts/PatrickHand-Regular.ttf`, `webui/static/admin/fonts/PatrickHand-Regular.woff2`; unmodified, format-converted for web) | SIL Open Font License 1.1 | github.com/google/fonts/tree/main/ofl/patrickhand (`LICENSES/font-patrickhand.txt`) |
| Bubblegum Sans font | — | Kawaii Pop theme UI font (`ui/qtquick/assets/fonts/BubblegumSans-Regular.ttf`, `webui/static/admin/fonts/BubblegumSans-Regular.woff2`; unmodified, format-converted for web) | SIL Open Font License 1.1 | github.com/google/fonts/tree/main/ofl/bubblegumsans (`LICENSES/font-bubblegumsans.txt`) |
| Almendra font | — | Fairy Garden theme UI font (`ui/qtquick/assets/fonts/Almendra-Bold.ttf`, `webui/static/admin/fonts/Almendra-Bold.woff2`; unmodified, format-converted for web) | SIL Open Font License 1.1 | github.com/google/fonts/tree/main/ofl/almendra (`LICENSES/font-almendra.txt`) |
| Bebas Neue font | — | Moonwalk theme UI font (`ui/qtquick/assets/fonts/BebasNeue-Regular.ttf`, `webui/static/admin/fonts/BebasNeue-Regular.woff2`; unmodified, format-converted for web) | SIL Open Font License 1.1 | github.com/google/fonts/tree/main/ofl/bebasneue (`LICENSES/font-bebasneue.txt`) |
| Comic Neue font | — | Web Hero theme UI font (`ui/qtquick/assets/fonts/ComicNeue-Bold.ttf`, `webui/static/admin/fonts/ComicNeue-Bold.woff2`; unmodified, format-converted for web) | SIL Open Font License 1.1 | github.com/crozynski/comicneue (`LICENSES/font-comicneue.txt`) |
| Rajdhani font | — | Night Guardian theme UI font (`ui/qtquick/assets/fonts/Rajdhani-SemiBold.ttf`, `webui/static/admin/fonts/Rajdhani-SemiBold.woff2`; unmodified, format-converted for web) | SIL Open Font License 1.1 | github.com/google/fonts/tree/main/ofl/rajdhani (`LICENSES/font-rajdhani.txt`) |
| Caveat font | — | Splash designer handwriting font (`ui/qtquick/assets/fonts/Caveat-Variable.ttf`) | SIL Open Font License 1.1 | github.com/google/fonts/tree/main/ofl/caveat (`LICENSES/font-caveat.txt`) |
| Dancing Script font | — | Splash designer script font (`ui/qtquick/assets/fonts/DancingScript-Variable.ttf`) | SIL Open Font License 1.1 | github.com/google/fonts/tree/main/ofl/dancingscript (`LICENSES/font-dancingscript.txt`) |
| Great Vibes font | — | Splash designer decorative script font (`ui/qtquick/assets/fonts/GreatVibes-Regular.ttf`) | SIL Open Font License 1.1 | github.com/google/fonts/tree/main/ofl/greatvibes (`LICENSES/font-greatvibes.txt`) |
| Pacifico font | — | Splash designer brush-script font (`ui/qtquick/assets/fonts/Pacifico-Regular.ttf`) | SIL Open Font License 1.1 | github.com/google/fonts/tree/main/ofl/pacifico (`LICENSES/font-pacifico.txt`) |
| 8-Bit Coin by TheDweebMan | Freesound 277215 | MuPiBox Classic button/touch feedback sound (`assets/system-sounds/classic_powerbutton.wav`) | CC0 1.0 | https://freesound.org/people/TheDweebMan/sounds/277215/ |
| Soft Retro Boot by xkeril | Freesound 827123 | Default MuPiBox startup sound (`assets/system-sounds/startup_soft_retro.mp3`) | CC0 1.0 | https://freesound.org/people/xkeril/sounds/827123/ |
| Low Battery by oysterqueen | Freesound 582986 | Default selectable MuPiBox battery warning sound (`assets/system-sounds/battery_low_oyster.mp3`) | CC0 1.0 | https://freesound.org/people/oysterqueen/sounds/582986/ |

### MuPi & die verlorenen Noten – third-party artwork and music

The game "MuPi & die verlorenen Noten" (MuPi & the Lost Notes) uses the
following third-party works. Characters, enemies, menus, the title artwork
and all other game graphics and sound effects are original MuPiBox NG
assets. Details, sources and the exact processing are in the listed
`LICENSES/` files, which are shipped with every release and shown in the
Admin under **About**.

| Work | Author | Used as | License | Source / notice |
|---|---|---|---|---|
| Game music 001 | phoenix_the_maker | Title/menu music loop (`assets/game-music/menu-719854-s16le-24k.pcm`) | **CC BY 4.0** – attribution required | https://freesound.org/people/phoenix_the_maker/sounds/719854/ (`LICENSES/mupi-game-menu-music-ccby.txt`) |
| Lively Meadow Victory Fanfare | Matthew Pablo | Level victory fanfare (`assets/game-music/victory-lively-meadow-s16le-48k.pcm`) | **CC BY 3.0** – attribution required | https://opengameart.org/content/lively-meadow-victory-fanfare-and-song (`LICENSES/mupi-victory-fanfare-ccby.txt`) |
| Loop Town | Fupi | Level background music (`assets/game-music/level-looptown-s16le-24k.pcm`) | CC0 1.0 | https://opengameart.org/content/loop-town (`LICENSES/mupi-game-loop-town-cc0.txt`) |
| Game Over Theme II | Cleyton Kauffman | Game over music (`assets/game-music/gameover-theme2-s16le-48k.pcm`) | CC0 1.0 | https://opengameart.org/content/game-over-theme-ii (`LICENSES/mupi-gameover-yawn-cc0.txt`) |
| NHFEA sound (as_d_yawn) | Roars Games | Yawn of stunned enemies (`assets/game-music/enemy-yawn-s16le-48k.pcm`) | CC0 1.0 | https://opengameart.org/content/nhfea-sound (`LICENSES/mupi-gameover-yawn-cc0.txt`) |
| Background Elements Redux | Kenney | Basis of trees and bushes in the pre-rendered level layers (`ui/qtquick/game/assets/`) | CC0 1.0 | https://opengameart.org/content/background-elements-redux (`LICENSES/mupi-game-nature-art-cc0.txt`) |
| Mountains and trees parallax background detail | Fupi | Basis of the distant mountains and tree line (`ui/qtquick/game/assets/`) | CC0 1.0 | https://opengameart.org/content/mountains-and-trees-parallax-background-detail (`LICENSES/mupi-game-nature-art-cc0.txt`) |

Required attributions: "Game music 001" by phoenix_the_maker, licensed under
CC BY 4.0 (https://creativecommons.org/licenses/by/4.0/); "Lively Meadow
Victory Fanfare" by Matthew Pablo (http://www.matthewpablo.com), licensed
under CC BY 3.0 (https://creativecommons.org/licenses/by/3.0/). Both were
converted to mono PCM, resampled and given short fades; the compositions are
unchanged.

### Bundled notification sounds (six CC0 audio files)

These sound recordings are separately licensed and are **not** subject to the
PolyForm Noncommercial License restrictions. All six recordings may be used,
modified and redistributed independently, including in commercial projects,
without requiring attribution. The MuPiBox-NG source code, character, name,
logos, and branding remain separately protected.

| Sound | File in release | Creator / origin | License | Source |
| --- | --- | --- | --- | --- |
| Original Bubble Pop | `system-sounds/notification_bubble_pop.mp3` | arttim; MuPiBox version adjusted for notification playback | CC0 1.0 | https://freesound.org/people/arttim/sounds/733264/ |
| MuPi Soft Chime | `system-sounds/notification_soft_chime.wav` | MuPiBox NG / Olaf Splitt, generated specifically for this project | CC0 1.0 | Original |
| Bubble Pop 2.0 | `system-sounds/notification_bubble_pop_2.wav` | MuPiBox NG / Olaf Splitt, generated specifically for this project | CC0 1.0 | Original |
| Retro 8-Bit | `system-sounds/notification_retro.wav` | MuPiBox NG / Olaf Splitt, generated specifically for this project | CC0 1.0 | Original |
| Crystal Chime | `system-sounds/notification_crystal.wav` | MuPiBox NG / Olaf Splitt, generated specifically for this project | CC0 1.0 | Original |
| Gentle Wood | `system-sounds/notification_wood.wav` | MuPiBox NG / Olaf Splitt, generated specifically for this project | CC0 1.0 | Original |

The five new files are synthesized using oscillators and envelopes, without
sampling third-party recordings. The synthesizer script is separately licensed
as part of MuPiBox software and is not included in this audio-file grant.
CC0 1.0 legal details: https://creativecommons.org/publicdomain/zero/1.0/
The license and sound file list are also shipped in
`LICENSES/notification-sounds-cc0.txt`.


The bundled Go libraries are permissively licensed and compatible with distribution
alongside MuPiBox NG's source-available core; attribution notices remain required, with
no source-offer obligation for those libraries.

### github.com/andybalholm/brotli (MIT)

```
Copyright (c) 2009, 2010, 2013-2016 by the Brotli Authors.

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in
all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT.  IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
THE SOFTWARE.
```

### github.com/mattn/go-sqlite3 (MIT)

```
The MIT License (MIT)

Copyright (c) 2014 Yasuhiro Matsumoto

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

### github.com/coder/websocket (ISC)

```
Copyright (c) 2025 Coder

Permission to use, copy, modify, and distribute this software for any
purpose with or without fee is hereby granted, provided that the above
copyright notice and this permission notice appear in all copies.

THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
WHATSOEVER RESULTING FROM LOSS OF USE, DATA OR PROFITS, WHETHER IN AN
ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING OUT OF
OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
```

### github.com/skip2/go-qrcode (MIT)

```
Copyright (c) 2014 Tom Harwood

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in
all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

### golang.org/x/sys (BSD-3-Clause)

```
Copyright 2009 The Go Authors.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are
met:

   * Redistributions of source code must retain the above copyright
notice, this list of conditions and the following disclaimer.
   * Redistributions in binary form must reproduce the above
copyright notice, this list of conditions and the following disclaimer
in the documentation and/or other materials provided with the
distribution.
   * Neither the name of Google LLC nor the names of its
contributors may be used to endorse or promote products derived from
this software without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
"AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT
OWNER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL,
SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT
LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE,
DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY
THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
(INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
```

### github.com/grandcat/zeroconf (MIT)

```
The MIT License (MIT)

Copyright (c) 2016 Stefan Smarzly
Copyright (c) 2014 Oleksandr Lobunets

Note: Copyright for portions of project zeroconf.sd are held by Oleksandr
      Lobunets, 2014, as part of project bonjour. All other copyright for
      project zeroconf.sd are held by Stefan Smarzly, 2016.

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.

```

### github.com/miekg/dns (BSD-3-Clause)

```
Copyright (c) 2009 The Go Authors. All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are
met:

   * Redistributions of source code must retain the above copyright
notice, this list of conditions and the following disclaimer.
   * Redistributions in binary form must reproduce the above
copyright notice, this list of conditions and the following disclaimer
in the documentation and/or other materials provided with the
distribution.
   * Neither the name of Google Inc. nor the names of its
contributors may be used to endorse or promote products derived from
this software without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
"AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT
OWNER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL,
SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT
LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE,
DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY
THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
(INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.

As this is fork of the official Go code the same license applies.
Extensions of the original work are copyright (c) 2011 Miek Gieben
```

### github.com/cenkalti/backoff (MIT)

```
The MIT License (MIT)

Copyright (c) 2014 Cenk Altı

Permission is hereby granted, free of charge, to any person obtaining a copy of
this software and associated documentation files (the "Software"), to deal in
the Software without restriction, including without limitation the rights to
use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
the Software, and to permit persons to whom the Software is furnished to do so,
subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS
FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR
COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER
IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN
CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
```

### golang.org/x/net (BSD-3-Clause)

```
Copyright (c) 2009 The Go Authors. All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are
met:

   * Redistributions of source code must retain the above copyright
notice, this list of conditions and the following disclaimer.
   * Redistributions in binary form must reproduce the above
copyright notice, this list of conditions and the following disclaimer
in the documentation and/or other materials provided with the
distribution.
   * Neither the name of Google Inc. nor the names of its
contributors may be used to endorse or promote products derived from
this software without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
"AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT
OWNER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL,
SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT
LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE,
DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY
THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
(INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
```

### golang.org/x/crypto (BSD-3-Clause)

```
Copyright (c) 2009 The Go Authors. All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are
met:

   * Redistributions of source code must retain the above copyright
notice, this list of conditions and the following disclaimer.
   * Redistributions in binary form must reproduce the above
copyright notice, this list of conditions and the following disclaimer
in the documentation and/or other materials provided with the
distribution.
   * Neither the name of Google Inc. nor the names of its
contributors may be used to endorse or promote products derived from
this software without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
"AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT
OWNER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL,
SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT
LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE,
DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY
THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
(INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
```

### Press Start 2P (SIL Open Font License 1.1)

Full OFL 1.1 text: `LICENSES/press-start-2p.txt` (must ship alongside the
font file in any release artifact; the OFL forbids selling the font by
itself but permits bundling it with software, which is what MuPiBox does).

### Code ported from MuPiBox Classic

The PN5180 reader (`internal/rfid/pn5180_spi_linux.go`) is a Go port of
`extensions/nfc/pn5180.py` from MuPiBox Classic (github.com/splitti/MuPiBox),
MIT License, Copyright MuPiBox.de (`LICENSES/mupibox-classic-mit.txt`).

## B. Downloaded from upstream by the installer (never bundled)

MuPiBox's own tarball/artifact never contains these; the installer causes
the user's own device to fetch them directly from the upstream source.

| Component | Pinned version | Purpose | License | Upstream source |
| --- | --- | --- | --- | --- |
| go-librespot | v0.10.0 (SHA-256 verified, fail-closed) | Spotify Connect playback, own process | GPL-3.0 | github.com/devgianlu/go-librespot |
| Spotify Soloist | official current ARM64 build, downloaded on demand | Spotify Connect playback, own process | Spotify Terms and Conditions of Use; bundled OSS notices published by Spotify | developer.spotify.com/documentation/soloist |
| Piper TTS engine (`piper-tts`) | 1.8.0 (pinned) | TTS synthesis, own subprocess (stdin/stdout IPC via a dedicated venv) | GPL-3.0-or-later | github.com/OHF-Voice/piper1-gpl (PyPI: piper-tts) |
| Python `audible` package | 0.12.0 (pinned) | Experimental Audible account/API helper, own subprocess in a dedicated venv | AGPL-3.0 | github.com/mkb79/Audible (PyPI: audible) |
| espeak-ng (transitive, embedded in piper1-gpl) | as pinned by piper-tts 1.8.0 | phonemization for Piper | GPL (typically GPL-3.0) | github.com/espeak-ng/espeak-ng |
| Piper voice models (52 selectable of 53 catalog entries, see below) | per-voice, on demand | TTS voices | per voice: CC0 / CC-BY / CC-BY-SA / Apache-2.0 / Public Domain / dataset-specific | huggingface.co/rhasspy/piper-voices |

Neither go-librespot, Sendspin player, Spotify Soloist, Piper nor the Python `audible`
package is linked into MuPiBox's own Go binary. They run as independent
processes MuPiBox communicates with over local APIs/IPC. The Audible package
is installed into its own virtual environment from PyPI and keeps its
AGPL-3.0 license.

MuPiBox does not redistribute Spotify Soloist. Spotify explicitly requires
users to download Soloist from Spotify's official download service and to
use their own Soloist API key. `scripts/install-soloist.sh` performs that
direct download on the user's device; no Soloist binary or archive is stored
on releases.mupibox.de or inside a MuPiBox artifact. Soloist builds are
time-limited by Spotify and must be refreshed from Spotify when required.
Spotify publishes the applicable third-party notices for software included
inside Soloist.

go-librespot and Piper are likewise downloaded on the user's own device by
the installer scripts (`scripts/install-go-librespot.sh`,
`scripts/install-piper-engine.sh`). The go-librespot download is checksum-verified.
The independent Sendspin variant is built from the pinned upstream commit
with verified Go modules and checksum-verified build-only Debian Opus packages.
The signed MuPiBox release contains the binary, upstream and linked-module
license texts, and the downstream patch. It links to the device's libopus0,
which remains maintained by the distribution.

### Piper voice catalog (`internal/tts/manifest/voices.json`)

| Voice | Tier | License | Offered in first Alpha? |
| --- | --- | --- | --- |
| de-DE thorsten (medium) | mandatory | CC0 | yes |
| de-DE thorsten (high) | optional | CC0 | yes |
| de-DE thorsten_emotional_neutral (medium) | optional | CC0 | yes |
| de-DE thorsten_emotional_amused (medium) | optional | CC0 | yes |
| de-DE thorsten_emotional_whisper (medium) | optional | CC0 | yes |
| de-DE mls_2422 (medium) | optional | CC BY 4.0 | yes |
| de-DE mls_4536 (medium) | optional | CC BY 4.0 | yes |
| de-DE mls_9565 (medium) | optional | CC BY 4.0 | yes |
| de-DE mls_5055 (medium) | optional | CC BY 4.0 | yes |
| de-DE mls_2037 (medium) | optional | CC BY 4.0 | yes |
| de-DE mls_10148 (medium) | optional | CC BY 4.0 | yes |
| de-DE mls_6507 (medium) | optional | CC BY 4.0 | yes |
| de-DE mls_3990 (medium) | optional | CC BY 4.0 | yes |
| de-DE kerstin (low) | optional | CC0 | yes |
| de-DE ramona (low) | optional | M-AILABS Speech Dataset License | yes |
| en-GB vctk (medium) | mandatory | CC BY 4.0 | yes |
| en-GB cori (high) | optional | Public Domain (LibriVox dataset) | yes |
| en-GB vctk_p236 (medium) | optional | CC BY 4.0 | yes |
| en-GB vctk_p264 (medium) | optional | CC BY 4.0 | yes |
| en-GB vctk_p250 (medium) | optional | CC BY 4.0 | yes |
| en-GB cori (medium) | optional | Public Domain (LibriVox dataset) | yes |
| en-GB northern_english_male (medium) | optional | CC BY-SA 4.0 | yes |
| en-US libritts_r (medium) | mandatory | CC BY 4.0 | yes |
| en-US ljspeech (high) | optional | Public Domain | yes |
| en-US libritts_high_p3922 (high) | optional | CC BY 4.0 | yes |
| en-US libritts_high_p8699 (high) | optional | CC BY 4.0 | yes |
| en-US libritts_high_p4535 (high) | optional | CC BY 4.0 | yes |
| en-US kristin (medium) | optional | Public Domain (LibriVox dataset) | yes |
| en-US joe (medium) | optional | CC0 | yes |
| fr-FR siwis (medium) | mandatory | CC-BY 4.0 | yes |
| es-ES davefx (medium) | mandatory | CC0 | yes |
| nl-NL pim (medium) | mandatory | CC0 | yes |
| ru-RU denis (medium) | mandatory | CC0 | yes |
| sv-SE nst (medium) | mandatory | CC0 | yes |
| it-IT serena (medium) | optional | CC-BY-4.0 | yes |
| it-IT serena (high) | optional | CC-BY-4.0 | yes |
| da-DK talesyntese (medium) | optional | CC0 | yes |
| nb-NO talesyntese (medium) | optional | CC0 | yes |
| fi-FI harri (medium) | optional | CC0 | yes |
| pl-PL darkman (medium) | optional | CC0 | yes |
| cs-CZ jirka (medium) | optional | CC0 | yes |
| pt-PT tugao (medium) | optional | CC0 | yes |
| uk-UA ukrainian_tts (medium) | optional | CC0 | yes |
| tr-TR dfki (medium) | optional | **CC BY-NC-SA 4.0 (non-commercial)** | **no -- excluded (`alpha_excluded: true`)** |
| el-GR rapunzelina (medium) | optional | CC0 | yes |
| hu-HU anna (medium) | optional | CC0 | yes |
| ro-RO mihai (medium) | optional | CC0 | yes |
| sk-SK lili (medium) | optional | CC0 | yes |
| ca-ES upc_ona (medium) | optional | CC BY-SA 3.0 ES | yes |
| pl-PL bass (high) | optional | Apache-2.0 | yes |
| uk-UA mykyta (high) | optional | Apache-2.0 | yes |
| uk-UA tetiana (high) | optional | Apache-2.0 | yes |
| es-MX claude (high) | optional | Apache-2.0 | yes |

CC-BY / CC-BY-NC-SA voices require attribution; each entry's
`source_url` in `voices.json` links to its upstream MODEL_CARD with the
required attribution text. No voice is ever bundled -- each is fetched
individually, on demand, only after its own license is known.

### Optional online TTS services

MuPiBox can alternatively use external TTS services. Provider software, voice
models and service content are not bundled or redistributed by MuPiBox. Only
when an online provider is selected is text that needs synthesis sent to that
provider. Generated audio is cached locally and reused for identical requests.

- **Microsoft Azure Speech** uses Microsoft's official HTTPS REST API. The user
  supplies their own Speech API key and Azure region; the key is stored locally
  outside the public box settings. Use is subject to Microsoft's current Azure
  AI Services terms and pricing.
- **Google Cloud Text-to-Speech** uses Google's official HTTPS REST API. The user
  imports a dedicated Google Cloud service-account JSON. MuPiBox stores that
  credential locally outside the public box settings, exchanges its signed JWT
  for short-lived OAuth access tokens and never returns the private key through
  the Admin settings API. Billing must be enabled for the selected Google Cloud
  project; usage is subject to Google's current Cloud Platform / Text-to-Speech
  terms and pricing.
- **Google Translate Classic** is an optional experimental compatibility mode
  matching the long-standing MuPiBox Classic approach. It uses Google's
  undocumented `translate.google.com/translate_tts` functionality without an
  API key. It is not Google Cloud Text-to-Speech, has no service-level
  guarantee, and may stop or change without notice. The Admin UI labels it
  experimental / best effort. MuPiBox converts the returned MP3 to WAV locally
  with ffmpeg and caches it like all other TTS output.

## C. Installed from DietPi/Debian packages (never redistributed by MuPiBox)

Installed from Debian/DietPi package repositories by
`scripts/install-dietpi.sh`; in the current public installer/tarball
distribution model Debian is the distributor and MuPiBox does not bundle
or mirror these package binaries itself.

**Important distribution boundary:** this statement does not automatically
cover a future prebuilt MuPiBox SD-card image or appliance that already
contains these packages. Before distributing such an image, its complete
package set must receive a separate GPL/LGPL compliance review, including
any required source-code offer/copy, license texts, attribution and
installation/re-linking information for the exact Qt and other package
versions included.

| Component | Role | License (informational) |
| --- | --- | --- |
| Qt 6 runtime: QtQuick, QtQuick.Window, QtQuick.Controls | native UI framework | LGPLv3 (open-source Qt edition) |
| mpv | audio/media playback | GPLv2-or-later / LGPL build-dependent |
| ALSA utilities | audio backend | LGPL |
| ffmpeg | media handling (mpv dependency) | LGPL/GPL depending on build configuration |
| wpasupplicant | WLAN | BSD-style |
| bluez | Bluetooth | GPL-2.0 |
| rfkill, util-linux, iproute2 | system utilities | GPL-2.0 |
| samba | file sharing | GPL-3.0 |
| fonts-dejavu-core, fonts-terminus | system fonts | Bitstream Vera-style / Public Domain |

MuPiBox no longer installs `qml6-module-qtquick-virtualkeyboard` /
`qt6-virtualkeyboard-plugin` (removed -- see the licensing round: Qt Quick
Virtual Keyboard is GPLv3-only with no LGPL option, and MuPiBox's own QML
directly imported/used it in-process, which is a materially different
situation from invoking an independent tool like `mpv` as a subprocess.
Replaced with MuPiBox's own `ui/qtquick/MupiKeyboard.qml`, which is covered
by the PolyForm Noncommercial License 1.0.0).

### Downloaded only when parents set up the TIDAL app

Nothing of this is part of a MuPiBox-NG package. When parents set up the
optional TIDAL app, the box downloads these exact files from PyPI, checked by
hash (`internal/tidalapp/requirements.lock`), into a folder of their own. A
separate Python process uses them unmodified; removing the setup deletes them.

| Component | Version | License |
| --- | --- | --- |
| tidalapi | 0.8.11 | LGPL-3.0-or-later |
| certifi | 2026.11.20 | MPL-2.0 |
| requests | 2.34.2 | Apache-2.0 |
| python-dateutil | 2.9.0.post0 | Apache-2.0 / BSD-3-Clause |
| idna, isodate | 3.22, 0.7.2 | BSD-3-Clause |
| typing-extensions | 4.16.0 | PSF-2.0 |
| charset-normalizer, mpegdash, pyaes, ratelimit, six, urllib3 | 3.5.3, 0.4.1, 1.6.1, 2.2.1, 1.17.0, 2.8.0 | MIT |

## MuPiBox-NG's own code and original assets

Original project material is covered by `LICENSE`/`NOTICE` (PolyForm
Noncommercial License 1.0.0) to the extent of the licensor's rights. This
includes the original Go, QML and web UI code, including
`ui/qtquick/MupiKeyboard.qml`, and original project assets not separately
licensed. Third-party materials keep their own terms. Branding rights
are distinct from copyright permissions; see `TRADEMARK.md`.

This notice also describes dependencies and assets used in distributed device
releases, which may not all be included in this source snapshot. Earlier
device releases retain their original license terms.

## Resolved items (kept here for history)

- **Qt Quick Virtual Keyboard removal**: remains important for the current
  noncommercial licensing model because the removed module is GPLv3-only and
  was directly imported/used in-process. It was removed entirely and replaced
  with `MupiKeyboard.qml`; the remaining Qt modules actually imported
  (QtQuick, QtQuick.Window, QtQuick.Controls) are LGPLv3 in the open-source
  edition and are used as dynamic system packages.
- **Material Design Icons notice removed**: `LICENSES/material-design-icons.txt`
  referenced an icon set with no bundled file, no runtime reference and no
  build dependency anywhere in the current codebase (the UI paints its
  icons on a `Canvas`, see `root.paintPlayerIcon`) -- confirmed via
  repository search before removal, not preserved merely because it
  existed historically.
### Local browser-terminal assets

| Component | Version | Purpose | License | Source |
| --- | --- | --- | --- | --- |
| @xterm/xterm | 6.0.0 | Local browser-side PTY terminal emulator | MIT (LICENSES/xterm.txt) | github.com/xtermjs/xterm.js |
| @xterm/addon-fit | 0.11.0 | Resize terminal to available panel | MIT (LICENSES/xterm-addon-fit.txt) | github.com/xtermjs/xterm.js |

Bundled, served by the MuPiBox itself; no external CDN or telemetry endpoints.

### DietPi configuration templates

The DietPi-derived `deploy/dietpi-mupibox*.txt` and
`deploy/dietpi-wifi.example.txt` templates retain the upstream DietPi GPL-2.0
license, not PolyForm. Upstream: https://github.com/MichaIng/DietPi.
The license text is included in `LICENSES/dietpi-gpl-2.0.txt`.
MuPiBox modifications configure the supported device profiles, public
installation defaults and neutral network examples. The templates are
distributed as editable text.


The test-derived source snapshot includes the optional Sendspin source
build recipes and downstream patches; it does not redistribute the
official compiled device artifact. The original synthesized shutdown
cue is described in `LICENSES/shutdown-mupibox-chime.txt`.
The MQTT client and its dependencies retain their own license terms.
See the license texts listed in the component table.

### github.com/eclipse/paho.mqtt.golang (EPL-2.0 OR EDL-1.0)

The full upstream license and notice texts are distributed in LICENSES/paho-mqtt-epl-2.0.txt, LICENSES/paho-mqtt-edl-1.0.txt and LICENSES/paho-mqtt-notice.txt.

### github.com/gorilla/websocket (BSD-2-Clause)

Copyright (c) 2013 The Gorilla WebSocket Authors. All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are met:

  Redistributions of source code must retain the above copyright notice, this
  list of conditions and the following disclaimer.

  Redistributions in binary form must reproduce the above copyright notice,
  this list of conditions and the following disclaimer in the documentation
  and/or other materials provided with the distribution.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS" AND
ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE IMPLIED
WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE ARE
DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT HOLDER OR CONTRIBUTORS BE LIABLE
FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL
DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR
SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER
CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY,
OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.

### golang.org/x/sync (BSD-3-Clause)

Copyright 2009 The Go Authors.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are
met:

   * Redistributions of source code must retain the above copyright
notice, this list of conditions and the following disclaimer.
   * Redistributions in binary form must reproduce the above
copyright notice, this list of conditions and the following disclaimer
in the documentation and/or other materials provided with the
distribution.
   * Neither the name of Google LLC nor the names of its
contributors may be used to endorse or promote products derived from
this software without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
"AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT
OWNER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL,
SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT
LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE,
DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY
THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
(INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.

## GeoNames German postal code data

Approximate German postcode centroids derived from the public GeoNames postal code dataset (https://www.geonames.org/), CC BY 4.0 as stated in the downloaded source archive. See internal/server/weatherdata/README.md for provenance, transformations and attribution. This data is distributed separately from the source-code licence.
