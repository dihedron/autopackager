# Signing keys

Every packaging repository has its own keys: a GPG key (RSA 4096, signing only, expiring
after two years) for `deb`, `rpm` and `SHA256SUMS`, and an RSA 4096 key for `apk`.

Run these in the packaging repository, with `gh` logged in with admin rights:

```bash
$> autopackager key generate --out ~/keys/myproduct
$> autopackager key publish  --from ~/keys/myproduct
$> git add keys && git commit -m "feat: add the signing public keys" && git push
$> autopackager key upload   --from ~/keys/myproduct
$> gh secret list --env release
```

Commit the public keys **before** uploading the private ones. `upload` shows the target
repository, creates the `release` environment restricted to `main`, and sets
`GPG_PRIVATE_KEY`, `GPG_PASSPHRASE` and `APK_PRIVATE_KEY`. From then on, scheduled runs
publish by themselves.

## The key directory

| File | Content |
| :--- | :--- |
| `gpg.key` | GPG private key, protected by the passphrase |
| `gpg.passphrase` | the passphrase, **in clear text** |
| `gpg.revoke.asc` | revocation certificate |
| `apk.key` | apk private key, **not** protected |
| `<package>.gpg.pub`, `<package>.rsa.pub` | public keys |

Move the directory to encrypted offline storage. GitHub cannot return secret values, and
whoever holds the directory can sign packages as you.

## Rotation and revocation

To rotate, generate into a new directory, run `publish` and `upload` with `--replace`, and
announce the new keys in the next release notes. If a key leaks, import
`gpg.revoke.asc`, publish the revoked key, rotate at once and say which releases are
affected.
