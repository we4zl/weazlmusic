# We4zlMusic Web: The Sovereign Acoustic Deck

**Release 1.0** · Version `1.0.1` · Git tag `v1.0.1`

**We4zlMusic is a frontend for Navidrome**, with Internet radio and a native Subweazl backend, stamped with the new We4zlMusic mascot. Navidrome manages your music library; We4zlMusic provides the listening interface. One Go binary serves the UI, the authenticated API, and the audio pipeline.

**We4zlMusic and Navidrome can run on the same host**, or on separate machines. Connect We4zlMusic to your existing Navidrome installation, or install Navidrome alongside it.

No frontend framework bloat. No Node runtime. No cloud identity brokers. Zero telemetry. Just pure, unadulterated acoustic grindage on your local bare metal.

Complete endpoint documentation: [API reference](docs/API_REFERENCE.md) (native v1, browser API, media, artwork, radio, Mood and Flight Recorder).

## Experimental HiFi Walker H2 firmware

We4zlP0D X 1.0 turns the USB-C HiFi Walker H2 (hw4, Ingenic X1000) into an offline companion for We4zlMusic. Build H64 adds faster menu feedback, six-row library views and a reading hold for long track titles. It plays synced music and Flight Recorder from microSD through Bluetooth headphones.

The player firmware was developed from the ground up. Its player and board code reuse no code from the original H2 firmware or Rockbox. The Bluetooth controller runs separate Broadcom microcode supplied with the factory firmware. The 1.0 kit uses the owner's copy of that patch to reproduce the hardware-tested USB updater.

[Download the experimental H2 1.0 flash kit](https://github.com/we4zl/weazlmusic/releases/tag/hifiwalker-h2-v1.0) · [Compatibility and installation](Firmware/HifiWalker/1.0/README.md) · [Factory installation via H51](Firmware/HifiWalker/H51/README.md#first-install-on-a-factory-player-experimental).

## Ignition

Boot the rig using Docker. This Compose file starts We4zlMusic only; run Navidrome separately on the same host or another reachable machine, then configure its URL under **Account → Installation settings**. No Navidrome URL is preconfigured.

```sh
git clone https://github.com/we4zl/weazlmusic.git
cd weazlmusic
docker compose up -d
```

The default Compose stack creates its own data volume and uses built-in settings.
For an existing checkout, run `git pull --ff-only` before `docker compose up -d`.
Compose builds the source in the checkout even when a local image already exists.
Set `SOURCE_REVISION` to record the checked-out SHA in the optional image label. See
[clean Compose verification](docs/DEPLOYMENT.md#verify-the-published-compose-build).

Hit **http://localhost:4000**, or your machine's IP on port 4000. Compose publishes to `0.0.0.0:4000`.

### Sysop Bootstrap & Access

Fresh data volumes spin up with a local-only administrator account. This local vault is isolated; the password is for We4zlMusic only and is never sent to your Navidrome instance.

1. Sign in as `weazladmin` / `admin`. **Change this password immediately** under **Account → Change password**.
2. Navigate to **Account → Installation settings** and lock in your shared Navidrome backend URL.
3. Sign out, then drop back in using your actual Navidrome credentials.

Normal users authenticate against the configured Navidrome server. We4zlMusic stores only the Navidrome API token and salt—never the plaintext password. The local `weazladmin` login acts as your emergency hatch if Navidrome goes dark. New users are provisioned in the app automatically upon their first successful Navidrome login.

### Network Ops

Your reverse proxy handles domain routing and TLS. We4zlMusic serves plain HTTP. Just forward to port 4000 and preserve the request `Host` header. Stream routes explicitly send `X-Accel-Buffering: no` for radio and Mood; ensure your proxy streams responses instead of choking on buffer limits.

| Variable | Default | Payload |
| --- | --- | --- |
| `LISTEN_ADDR` | `0.0.0.0:4000` | HTTP listener bind. |
| `DATA_DIR` | `./data` (`/data` in Docker) | Encrypted user settings, SQLite vault, recording assets, and AES-GCM key. |
| `COOKIE_SECURE` | `false` | Set to `true` to restrict session cookies to HTTPS entry points. |

*Same-host setup: when both services run directly on the host, We4zlMusic can reach Navidrome through its loopback URL and listening port. When they run in separate containers, put them on a shared Docker network and use Navidrome’s service name and container port. For a container connecting to a host service, use a host address reachable from that container. `localhost` inside a container means the container itself. The same networking rules apply to your LLM endpoint.*

## The Deck: What Works

* **Sovereign Sessions:** Navidrome sign-in, independent local admin, persistent revocable native devices, and AES-GCM encrypted upstream connection settings.
* **Library Interface:** Horizontal 16-album recent shelf, paginated browsing, scrolling sidebar, live search, real cover art, and Navidrome-synced favorites.
* **Playback Control:** Browser playback, seek, volume, shuffle, queue restoration, and mobile queue access.
* **Playlist Mutability:** Create, append, remove, or nuke playlists. Operations write directly to the configured Navidrome user's account. Read-only for other users' playlists based on Navidrome permissions.
* **Radio Integration:** Seven public Weazltunes presets. On-demand SomaFM and Icecast directories, PLS/M3U resolution, and a same-origin radio relay. Switching to radio keeps your library queue intact. Live ICY titles scrape artist/track data when stations provide it.

**Deck Hotkeys:** `/` (search), `1` (home), `2` (albums), `3` (favorites), `4` (playlists), `5` (radio), `6` (queue), `M` (build Mood), `Space` (play/pause), `N`/`P` (next/previous), `?` (help).

## Learn song

Choose **Learn song** in the sidebar to search your library as you type or paste a YouTube link. **Pin to practice queue** saves a library song or YouTube video to your account. Reopen pins from **Practice queue** in the picker. Unpin from the queue or the open song. You can also right-click a library track or open its **⋯** menu and choose **Learn song**. Practice opens over your listening desk with the album art and a waveform drawn from the recording. **Back to library** or **Esc** returns you to the same view.

* Click the waveform to seek. Drag across a phrase, then click **Loop phrase**. Drag either edge or edit the A and B times to refine the loop.
* Under **Zoom**, use **− / +**, scroll the mouse wheel over the waveform, or pinch on a trackpad. Wheel and pinch zoom around the pointer. During playback the zoomed waveform follows the playhead, including when a phrase loops. Drag the yellow playhead to hear short passages at the pointer, even while paused. Hold it near an edge to scroll farther. Release to resume if you were playing.
* **Space** plays or pauses. While playing, **←** moves back 2.5 seconds and **→** moves forward 5 seconds. While paused, either arrow moves half a second.
* Practice at **1×, 0.8×, 0.5×, or 0.25×** with pitch correction. **Capo** shifts by whole semitones. **Fine tune** adjusts individual cents by ear against the **A440** reference. **Reset** returns fine tuning to zero while the loop keeps playing.
* **Vox reduction** lowers centered vocal frequencies in a stereo mix. Centered instruments can also get quieter.

For a YouTube link, the server opens the selected public video, fetches its thumbnail and audio, and sends the recording to the same practice controls. Mix and playlist parameters are ignored. Imports support individual videos up to 20 minutes and 96 MiB, with two simultaneous imports per server. Unavailable or restricted videos can fail. Compose includes yt-dlp; source installations need it on the server’s PATH. The import stays in memory for the request and does not add a track to Navidrome.

Library practice uses the signed-in account’s library stream. Use HTTPS or localhost for the audio worklet. The browser loads the selected recording into memory and applies the controls during playback. The audio engine is bundled with the server. [Signalsmith Stretch license](web/practice/vendor/LICENSE-signalsmith.txt).

## DJ-Weazl & Mood Generation

Drop the needle: **Pick up the needle** immediately fires a random library track and overwrites the queue with 30 random cuts (or as many as a smaller library supplies).

For algorithmic curation, navigate to **Account → LLM curator**. Point it to your reachable Ollama or vLLM endpoint, load the models, pick your brain of choice, and save. API keys are vaulted with account settings and never returned to the browser.

Play a library track, then hit **M** (or the **✧** button). Mood uses that track as the seed, firing up the local LLM to build or replace your **Mood** playlist in Navidrome. It hunts for 20 tracks, including the seed, from up to 240 library candidates, enforcing unique, valid IDs. Tracks write to Navidrome and queue up seamlessly as the model streams its output. Nuke the generation at any time by hitting **Stop Mood**, closing the page, or signing out. Tracks already accepted remain saved. No LLM cycles are burned while idle.

## Cryptography & Storage

The named `weazltunes-data` Docker volume holds the AES-GCM key and encrypted per-user configurations. **Back up the entire volume, including the key.**

Local passwords are salted and hashed via PBKDF2-HMAC-SHA256 (600,000 rounds). Navidrome passwords are exchanged for API auth tokens and are not persisted. Tokens and connection settings are encrypted at rest.

Restarting the container invalidates browser cookies, but native refresh sessions, schedules, and recording jobs persist. Swapping Navidrome connections rotates the current session and revokes native devices for that user to prevent ID collisions. Volume locks prevent dual-writer database corruption.

## Flight Recorder (The Tape Deck)

Subweazl backend implementation tracking: [SOL_WORKBOOK.md](SOL_WORKBOOK.md). Native API V1 contract (rev `2026-10-03.2`): [docs/SUBWEAZL_API_V1.md](docs/SUBWEAZL_API_V1.md).

Flight Recorder lives under Internet Radio. Lock in up to six saved favorites and schedule rips (once, daily, or specific weekdays) within local IANA time zones. Default capture is 4 hours; max is 12. Sessions crossing midnight handle UTC and DST bounds automatically. Logging out or closing the UI does not kill the server capture. Restart resumes the remaining scheduled window and records unavailable time as gaps.

The default recording profile is **FDK AAC-LC, 128 kbps, 44.1 kHz, stereo, M4A**. Six stations over six hours use roughly 2.07 GB before packaging. Set `CAPTURE_SOURCE_USER` to opt one account into preserving compatible AAC and MP3 broadcasts, or set `CAPTURE_SOURCE_AUDIO=true` to enable it for every account. Compatible audio is saved without re-encoding. Other broadcasts use the default recording profile.

* **Storage Limits:** Configure `CAPTURE_BUDGET_BYTES`, `CAPTURE_ACCOUNT_BUDGET_BYTES`, `CAPTURE_RESERVE_BYTES`, and `CAPTURE_RETENTION_DAYS` in your Compose `.env`. Defaults: 20 GiB installation budget, 10 GiB per account, 1 GiB disk-free reserve, retention off.
* **Chunking:** Capture holds 30-second recovery checkpoints. Finalization wraps contiguous audio into **~10-minute M4A files** without destructive re-encoding. Gaps and tails yield shorter files; existing finalized recordings stay unchanged. See [recording chunks](docs/RECORDER_CHUNKS.md).

The web player handles multi-station playback on a single timeline, syncing pauses and seeks across all recorded streams. Browsers target 5 minutes ahead, refilling when less than 4 minutes remain. Downloads use whole files, so ten-minute chunks can exceed that target; the selector offers 1, 3, 5 or 10 minutes. Cached seeks reuse downloaded audio. See [web buffering](docs/WEB_MEDIA_BUFFER.md). Download leases support HEAD/Range requests, immutable checksums, and verified atomic promotion.

The Now Playing footer lights up for recorded playback, with play/pause and seeking available across views. Keep multiple recordings and use their checkboxes with **Delete selected** to remove chosen server copies. Server deletion never silently removes phone copies. Native-device acceptance and verification boundaries are tracked in the [native handoff](docs/NATIVE_HANDOFF.md).

## System Boundaries & Limits

* Weazlpod hardware clients can negotiate cached MP3 CBR128k/44100/stereo for finite playback/downloads, recorded segments and a bounded live-radio relay. See the [firmware contract](docs/WEAZLPOD_FIRMWARE.md). Browser/iOS defaults remain compatible.
* Library playback relies on native browser codec support. Radio rips to seekable AAC-LC M4A. The live radio relay does not resolve HLS or YouTube URLs. Use Navidrome transcoding policies for unsupported local formats.
* Radio origins default to public internet. For LAN/split-DNS stations, set `RADIO_PRIVATE_ORIGINS=https://radio.yourdomain.com` in your Compose `.env` and recreate the service. Use comma-separated exact origins without paths or wildcards. Redirects and playlist targets are checked independently; metadata, link-local and loopback addresses remain blocked. See [radio troubleshooting](docs/RADIO_PRIVATE_ORIGINS.md).
* Native library scrobbles are supported with durable deduplication. Recorded radio does *not* submit library scrobbles.
* Navidrome retains ultimate authority over music permissions and normal-user authentication. The independent local administrator controls shared installation settings and its own password.
* Dedicated hostname or root path is required. No reverse-proxy subpathing.

## Dev Ops & Verification

Built for Go 1.26+. SQLite utilizes `modernc.org/sqlite`. The Docker image bundles required `ffmpeg`, `ffprobe`, and `fdkaac` binaries.

```sh
make dev                 # Local HTTP on 0.0.0.0:4000 (stop Docker first)
make test                # Go integration tests with race detector
make build               # Compiles bin/weazltunes
make mockup              # Legacy static mockup on localhost:4001
```

Browser acceptance tests use Playwright against an isolated, simulated Navidrome instance (`alice` and `bob` test accounts) with generated WAV audio. They never touch your production library.

```sh
npm --prefix tests install
tests/run-browser.sh     # Override Chromium path with BROWSER_BIN if needed
```

See the [phase plan](docs/PHASES.md), [verification record](docs/VERIFICATION.md), and [deployment notes](docs/DEPLOYMENT.md) for operational details and acceptance evidence.

Browser library search, contextual menus and original-file/collection downloads
are described in [UI_QUICK_ACTIONS.md](docs/UI_QUICK_ACTIONS.md).

Remote playback adds **Play on…** for currently available receivers owned by the signed-in user.
Receivers go offline after 30 seconds without reports (or when their connection closes).
Inactive receiver registrations are removed after seven days, checked during remote activity;
sign-in credentials are preserved so devices can register again. The server/browser
implementation and isolated simulator follow the [remote protocol](docs/REMOTE_PLAYBACK_V1.md).
Native receivers are separate follow-up work. Implementation/release tracking is in
the [Sol workbook](REMOTE_PLAYBACK_WORKBOOK.md). Deployed to production 2026-11-02;
native receiver implementation remains separate follow-up work.

## WEAZL and WE4ZL branding

Forking or reusing code does not grant permission to brand or market your own product with either the WEAZL™ or WE4ZL™ wordmark, the weazl head logo, or the tagline *Never Tax the Gig*™. See the [trademark and artwork notice](TRADEMARKS.md).
