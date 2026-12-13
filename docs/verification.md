# Verification

Before installing anything, `relup` checks the download in up to three ways: its checksum, its OpenPGP signature, and whether the release is immutable. `relup list` shows what was verified at each program's last install (`signature`, `immutable`, `checksum`, `none`, or `-` when nothing is recorded yet), and `relup update --dry-run` shows what would be checked.

`VERIFY_CHECKSUM` and `VERIFY_SIGNATURE` in a program's config set the policy; see [Configuration](configuration.md#program-config).

## Checksums

`relup` tries to verify the download in this order:

1. The SHA-256 digest GitHub lists for the file in the release.
2. A checksum file attached to the same release (`<file>.sha256`, `SHA256SUMS`, `checksums.txt` and similar). The line for exactly that file name is used, so `tool` and `tool.tar.gz` in the same list are never confused. Checksum files larger than 2 MB are ignored.

If the checksum does not match, the file is **not** installed. If the release publishes no checksum, `VERIFY_CHECKSUM` decides:

- `auto`: `relup` warns and asks before installing (`-y` does not answer for you);
- `required`: refused;
- `skip`: installed without the check.

The checksum comes from the same release as the download. It catches corrupted or swapped files, but it can't detect a release that was compromised at the source. That is what signatures are for.

## Signatures (OpenPGP)

Some projects sign their releases with an OpenPGP (GPG) key they keep off GitHub, for example KeePassXC, Mullvad and Cryptomator. A signature protects you even if the project's GitHub account is taken over: whoever takes it over can publish a release, but can't sign it.

### Trusting a key

The hard part is knowing which key is the right one, so `relup` asks you once:

```
KeePassXC's releases are signed with this OpenPGP key:
  KeePassXC Release <release@keepassxc.org>
  BF5A 669F 2272 CF43 24C1  FDA8 CFB4 C216 6397 D0D2
  Compare this fingerprint with the one on the project's own website (not on GitHub).
  If you trust it, relup will only install releases signed with this key from now on.
Trust this key for KeePassXC? [y/N]
```

This happens in the add wizard, or at the first install of a program you already track. `relup` reads the key's fingerprint from the signature and fetches the key from the public keyservers (keys.openpgp.org, then keyserver.ubuntu.com). If the key isn't there, it asks for the address of the key on the project's website, and uses it only if it is the key that made the signature. `-y` never answers this question.

If you decline, the program is installed with the checksum check only, and `relup` asks again next time; set `VERIFY_SIGNATURE='skip'` to stop that.

### After you trust a key

Its fingerprint is saved in the program's config (`SIGNING_KEY`), and every install checks the signature with `gpgv` against that key only:

- signed by that key: installed (`Signature OK`);
- signed by that key and also by another one (common while a project changes keys): installed; one good signature by the trusted key is enough;
- a bad signature, a signature by any other key only, or the trusted key has expired or was revoked: **not installed**. An old subkey of the trusted key that has expired doesn't matter as long as the signature was made with a valid one;
- no signature at all any more: `relup` warns and asks before installing, even with `-y`. If you go ahead and the earlier releases were immutable but this one isn't, you are asked about that too.

If the project really changed its key (it will say so on its website), remove `SIGNING_KEY` from the config with `relup edit <id>` and `relup` asks about the new key.

### Signature formats

`relup` understands:

- a signature of the file itself (`<file>.asc`, `<file>.sig`);
- a signature of a checksum file (`<file>.sha256.asc`, `SHA256SUMS.asc`/`.sig`). The file's checksum must be in that list and match;
- a checksum list with the signature inside it ("clearsigned").

A `.sig` file that isn't OpenPGP (minisign, which Tauri apps use, or cosign/sigstore) is ignored quietly, and `relup` goes on to the next signature it finds, if any. A signed checksum file that belongs to another file of the release (the `aarch64` build's, when you install the `x86_64` one) is skipped.

### Your keyring is not touched

Your own `gpg` keyring is never read or changed. `relup` works in a temporary folder of its own and keeps the keys you trust in `~/.local/share/relup/keys/`.

## Immutable releases

Some projects turn on GitHub's **immutable releases**. The files of such a release can't be changed or replaced after it is published, not even by the project's owner. Because `relup` checks every download against the checksum GitHub lists for that exact file, a matching checksum on an immutable release means you got exactly what was published. No extra tools are needed, and since the flag comes with the release list `relup` already downloads, it costs no extra API requests.

The add wizard, `relup update --dry-run` and `relup list` show whether a program's releases are immutable.

If a program's earlier releases were immutable and the new one is not, `relup` warns and asks before installing, even with `-y`. The project may have changed how it publishes, or someone else may have published the release. Once you accept, you aren't asked again until the project publishes immutable releases again.

This does not help if the project's GitHub account itself is taken over and a new release is published; a signature would. (GitHub also signs an *attestation* for immutable releases. Checking that signature needs the `gh` command-line tool or crypto tools most systems don't have, and it relies on GitHub just the same, so `relup` doesn't use it.)

## The `VERIFY_SIGNATURE` policy

`VERIFY_SIGNATURE` covers signatures and immutable releases together:

- `auto` (default): as described above.
- `required`: install only releases signed by the trusted key, and never ask. Until you have trusted a key for the program, immutable releases are accepted too. Once a key is trusted, an unsigned release is refused even if it is immutable, since a release published from a taken-over account can be immutable as well.
- `skip`: check neither.

## How a release is chosen

For each program, `relup` reads the repository's recent releases, up to 300 (skipping drafts, and pre-releases unless `PRERELEASES='yes'`), keeps those whose tag starts with `TAG_PREFIX`, and takes the newest one that has a file matching `ASSET_REGEX`. The version is the tag with the prefix (and a leading `v`) removed, and it is compared with the installed version (from `rpm` for `PKG`, or from what `relup` recorded for a single file).

- Build metadata after a `+` is ignored, so `1.19.0+65` installed counts as up to date against a `1.19.0` release.
- Versions written differently count as the same: `1.0` and `1.0.0`, or a `1.2.3-1` release and an installed `1.2.3`.
- An installed version that is the same as or newer than the latest release counts as up to date, so nothing is ever "updated" backwards.

Versions are compared number by number, the way `sort -V` does, with one addition: a final release is newer than its own pre-releases (`2.1.0` is newer than `2.1.0-beta.1`, `2.1.0-rc1` or rpm's `2.1.0~alpha`), so you are never left on a beta. This is not full semantic versioning, and `relup` relies on GitHub's own pre-release flag to tell pre-releases apart. If a project tags release candidates without flagging them, or uses an unusual scheme, check how it compares before trusting `relup update --all` with it.

After each install, `relup` checks the installed version again, so a package manager that quietly does nothing is reported as a failure.
