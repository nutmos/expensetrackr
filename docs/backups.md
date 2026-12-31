# Backups and restore

[`deploy/lightsail/backup.sh`](../deploy/lightsail/backup.sh) dumps the
database every night, whether or not anything was deployed, and can copy each
dump, encrypted, to a bucket off the instance. **Until you
[set up a bucket](#copying-off-the-instance), every backup is on the same disk
as the database** and is lost with the instance. Lightsail's automatic
snapshots (the instance's Snapshots tab) are worth turning on as well.

## What is kept

In `~/expensetrackr/backups/` on the instance, readable only by the deploy
user:

| Files | Made | Kept |
|---|---|---|
| `nightly-<UTC time>-v<schema version>.dump` | nightly, or by hand | the newest of each of the last 7 days that have one, and of each of the last 4 weeks |
| `expense-<UTC time>-v<schema version>...dump` | before every deploy ([Deploying](deploy.md#backups-and-rollback)) | the newest 5, and those of the last 7 days up to 40 in all |

The nightly days and weeks are counted over the dumps that exist, not back from
today, so if the timer stops working the old dumps stay. A second dump on the
same day replaces the first one on the instance (the bucket keeps both).

## The nightly timer

A deploy installs and updates the systemd timer `expensetrackr-backup.timer`.
It runs at 02:00 UTC plus up to an hour, as the deploy user; a run missed while
the instance was off is made up when it starts again.

```sh
cd ~/expensetrackr
./backup.sh                                  # dump (and copy) now
sudo systemctl start expensetrackr-backup    # the same, logged in the journal
journalctl -u expensetrackr-backup           # what happened
systemctl list-timers expensetrackr-backup.timer
```

A failed dump or upload exits non-zero and shows as a failed unit
(`systemctl --failed`). Nothing sends an alert. Each deploy prints a warning
when the last nightly dump, or the last copy to the bucket, is older than two
days.

The dump waits up to 15 minutes for a running deploy, and a deploy waits for a
dump in progress (not for the upload).

## Copying off the instance

Each nightly dump is encrypted on the instance to a certificate whose private
key **is not on the instance** (`openssl cms`, AES-256-GCM, RSA), then
uploaded as `nightly-....dump.cms`. A leaked bucket, or a stolen instance key,
does not reveal the data in it. Dumps made before a deploy are not uploaded.

### 1. Make the key pair (on your own computer)

Needs OpenSSL 3 (`openssl version`; the `openssl` that comes with macOS is
LibreSSL, which cannot decrypt these: use Homebrew's).

```sh
openssl req -x509 -newkey rsa:4096 -days 3650 -subj "/CN=expensetrackr backup" \
  -keyout backup-private.pem -out backup-recipient.pem
```

Choose a passphrase. Keep `backup-private.pem` and the passphrase somewhere
safe and in two places (a password manager, an offline drive): **without both,
the copies in the bucket cannot be read by anyone**. `backup-recipient.pem` is
public. An expired certificate still encrypts and decrypts.

### 2. Make the bucket

**Recommended: an S3 bucket** that the instance can only add to.

- Block all public access, turn on **versioning**, and leave the default
  encryption (SSE-S3; the upload check does not work with SSE-KMS).
- Create an IAM user for the instance with one access key and only this
  policy:

  ```json
  {"Version": "2012-10-17", "Statement": [
    {"Effect": "Allow", "Action": "s3:PutObject", "Resource": "arn:aws:s3:::<bucket>/*"}]}
  ```

- Let the bucket delete old copies, with a lifecycle rule:

  ```json
  {"Rules": [{"ID": "expire", "Status": "Enabled", "Filter": {},
    "Expiration": {"Days": 180},
    "NoncurrentVersionExpiration": {"NoncurrentDays": 180}}]}
  ```

A compromised instance can then neither read, list nor delete the copies, and
overwriting one leaves the old version in place. The rule deletes by age even
when no new copies arrive, so do not ignore the deploy's warning. For
protection from your own account's mistakes too, add S3 Object Lock with a
default retention.

A **Lightsail bucket** also works and is simpler, but its access keys can read
and delete everything in it, so a compromised instance could erase the history.
Turn on object versioning, and check how you will expire old copies.

### 3. Give the instance the settings

Repository settings, passed on by the deploy workflow (put the two secrets in
the `production` environment, see [Setting up GitHub](deploy.md#setting-up-github)):

| Setting | Meaning |
|---|---|
| `BACKUP_BUCKET` (variable) | Bucket name |
| `BACKUP_REGION` (variable) | Its region |
| `BACKUP_RECIPIENT_CERT` (variable) | Contents of `backup-recipient.pem` |
| `BACKUP_ACCESS_KEY_ID` (secret) | The instance's access key |
| `BACKUP_SECRET_ACCESS_KEY` (secret) | Its secret |

The next deploy writes them to `backup.env`, `backup-recipient.pem` and
`backup-credentials` in `~/expensetrackr/` (mode 600). Then run
`./backup.sh` there once: it should end with `Uploaded s3://...`.

Removing a repository setting does not remove the file. To stop copying,
delete the settings and `backup.env` on the instance.

The upload uses the instance's `aws` command, or the `amazon/aws-cli` image
when there is none.

## Restoring

Everything written after the dump you restore is not in the result.

### 1. Get the dump

**From the instance:** `ls ~/expensetrackr/backups/` and pick a `.dump` file.

**From the bucket**, on your own computer, signed in as yourself (the
instance's key cannot download):

```sh
aws s3 ls s3://<bucket>/
aws s3 cp s3://<bucket>/nightly-<time>-v<n>.dump.cms .
openssl cms -decrypt -binary -inform DER -in nightly-<time>-v<n>.dump.cms \
  -recip backup-recipient.pem -inkey backup-private.pem -out restore.dump
```

(The S3 console can download the file too.) Use the file only if `openssl`
succeeds. Then copy it to the instance, and delete your unencrypted copy when
you are done:

```sh
scp -i <instance key>.pem restore.dump ec2-user@<ip>:expensetrackr/backups/
```

**If the instance is lost**, first make a new one, point `LIGHTSAIL_IP_ADDR`
and `LIGHTSAIL_SSH_KEY_PAIR` (and DNS) at it, and run the deploy workflow. That
installs an empty database; then continue here.

### 2. Put it back

On the instance:

```sh
cd ~/expensetrackr
sudo docker stop expensetrackr-app
sudo docker exec expensetrackr-db createdb -U expense expense_new
sudo docker exec -i expensetrackr-db pg_restore -U expense -d expense_new --exit-on-error < backups/<file>.dump
sudo docker exec expensetrackr-db psql -U expense -d postgres \
  -v ON_ERROR_STOP=1 --single-transaction \
  -c "ALTER DATABASE expense RENAME TO expense_old" \
  -c "ALTER DATABASE expense_new RENAME TO expense"
sudo docker start expensetrackr-app
```

The app migrates an older dump when it starts. If the dump's `-v<n>` is newer
than the running image understands, the app will not start: run the deploy
workflow with an image that matches. When the site shows what you expect:

```sh
sudo docker exec expensetrackr-db dropdb -U expense expense_old
```

## Test your restore

A backup that has never been restored is not known to work. After setting up
the bucket, and then every few months, on your own computer with Docker:

1. On the instance, run `./backup.sh`, then count the rows:

   ```sh
   cat > count.sql <<'SQL'
   SELECT table_name, (xpath('/row/c/text()', query_to_xml(format(
     'SELECT count(*) AS c FROM %I.%I', table_schema, table_name), false, true, '')))[1]::text::bigint
   FROM information_schema.tables
   WHERE table_schema = 'public' AND table_type = 'BASE TABLE' ORDER BY 1;
   SQL
   sudo docker exec -i expensetrackr-db psql -U expense -d expense -At < count.sql
   ```

2. On your computer, download and decrypt that dump from the bucket
   (above), make the same `count.sql`, and restore into an empty Postgres of
   the same major version as `PG_IMAGE` in `deploy.sh`:

   ```sh
   docker run -d --name restore-test -e POSTGRES_USER=expense \
     -e POSTGRES_PASSWORD=restore-test -e POSTGRES_DB=expense postgres:18-alpine
   sleep 10
   docker exec -i restore-test pg_restore -U expense -d expense --exit-on-error < restore.dump
   docker exec -i restore-test psql -U expense -d expense -At < count.sql
   docker rm -f -v restore-test
   ```

The counts must match, apart from anything written between the dump and the
count. Delete `restore.dump` afterwards.
