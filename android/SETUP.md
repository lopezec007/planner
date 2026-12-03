# Development machine setup (Debian 13)

What the Android build needs, installed system-wide. Google deprecated
`sdkmanager` in favour of a new `android` CLI that ships in the same
command-line tools zip; the steps below use the new one.

## 1. JDK

    apt install openjdk-21-jdk-headless

## 2. Android SDK

The command-line tools zip ("Command line tools only" at the bottom of
https://developer.android.com/studio) is already unpacked at
`/opt/android-sdk/cmdline-tools/`. Install the SDK packages with the
`android` CLI from that directory:

    cd /opt/android-sdk/cmdline-tools/bin
    ./android --sdk=/opt/android-sdk sdk install platform-tools build-tools/36.0.0 platforms/android-36 platforms/android-37
    ./android --sdk=/opt/android-sdk sdk list

- Leave out `platforms/android-37` if it is not offered yet.
- Package names use slashes (`platforms/android-36`); the old `;` form is
  still accepted.
- Accept licences if prompted. If a Gradle build later complains about
  licences, the deprecated tool still works for that:
  `./sdkmanager --sdk_root=/opt/android-sdk --licenses`
- If you installed as root, afterwards:

      chown -R "$USER:$USER" /opt/android-sdk

  Gradle sometimes installs missing SDK pieces during a build.

Emulator, optional (for UI tests without a phone):

    ./android --sdk=/opt/android-sdk sdk install emulator system-images/android-36/default/x86_64
    adduser "$USER" kvm

The `default` image has no Google services, which matches GrapheneOS.

## 3. Environment

`/etc/profile.d/android.sh`:

    export ANDROID_HOME=/opt/android-sdk
    export PATH="$PATH:/opt/android-sdk/cmdline-tools/bin:/opt/android-sdk/platform-tools"

`~/.androidrc` (one line, so `--sdk` is not needed on every `android` call):

    --sdk=/opt/android-sdk

`/etc/profile.d` is read by login shells only; a terminal inside an editor
usually is not one, so also add to `~/.bashrc`:

    . /etc/profile.d/android.sh

(The `make android*` targets default `ANDROID_HOME` to `/opt/android-sdk`
anyway, and Gradle also reads `android/local.properties`, gitignored,
containing `sdk.dir=/opt/android-sdk`.)

Gradle needs no install: the project's wrapper (`android/gradlew`) fetches
it.

## 4. Phone over USB

    apt install android-sdk-platform-tools-common

That package is only for the udev rules; use the `adb` from the SDK's
`platform-tools`.

On the phone, once:

1. Unlock Developer options: Settings → About phone (on some phones: → Software
   information) → tap **Build number** seven times.
2. Settings → System → Developer options → turn on **USB debugging**.
3. Plug the phone in and accept "Allow USB debugging?" from this computer,
   ticking "Always allow". Until then `adb devices` lists it as
   `unauthorized`; if it does not appear at all, switch the USB mode in the
   notification shade from "Charging only" to File transfer.

`make android-install` then pushes the debug build over `adb`; no
sideloading prompt is involved.

## 5. Publishing (optional)

    apt install gh
    gh auth login

Used by the release target to attach APKs to GitHub releases, which
Obtainium installs from.

## 6. Android Studio (optional)

Only if you want to open the project yourself: https://developer.android.com/studio,
pointed at `/opt/android-sdk`. Open the `android/` directory as the project,
not the repository root.

## On the phone

- Obtainium: https://github.com/ImranR98/Obtainium (also on Accrescent and
  F-Droid), pointed at this repository's GitHub releases.
- WireGuard: https://www.wireguard.com/install/

### Pointing the app at the server (Planner 2.0)

Planner 2.0 is behind the Burrow portal. There are two ways to tell the app
where that is and who is asking.

**With the Burrow app (1.3, Burrow 0.6.0 or later): nothing to type.**

1. Install the Burrow app and sign in there: the portal's address, your
   user, your password.
2. In Planner (first start, or Settings → Server → Change…): **Connect with
   Burrow**, and in the Burrow screen that opens, **Allow**.

The account in Planner is then whoever is signed in to Burrow, and follows
it. Should the sync status say "Burrow has signed this phone out" (the phone
was removed on Burrow's Account page, the password changed, or it went
unused for long), open Burrow and sign in again: Planner carries on by
itself, with what was changed meanwhile. "Burrow no longer lets Planner in"
means Planner was disconnected in the Burrow app: Settings → Server →
Connect with Burrow.

**By hand (1.2 and later): the portal's address with the planner's path,
and an API token.** Under "Set the server up by hand instead" in Setup.

1. In a browser, log in to Burrow as an admin, open **API tokens**, and make
   one for the app **planner** (name it after the phone). The token is shown
   once: copy it. (Doing this in the phone's own browser saves typing it.)
2. In the app (first start, or Settings → Server → Change…):
   - **Server address**: `https://<the portal's name>/planner`, with the port
     when the portal is not on 443, e.g. `https://burrow.example.com:8443/planner`.
     Type the `https://`; the portal needs a certificate browsers trust
     (Burrow's `deploy/setup-cert.sh`), not its self-signed one.
   - **API token**: paste it.
3. Connect, pick who you are, Finish.

"The server refused the API token" means the token is not one of Burrow's
for the app planner (mistyped, deleted, or made for another app), or that the
address lacks the `/planner` path. Nothing queued on the phone is lost while
that is so; it is sent once the token is right.

Coming from 1.1: the address changes (it was `host:8080`), which makes the
app start from a fresh copy of the server's data, so sync the phone against
the old server before moving the server to 2.0. Users are no longer added,
renamed, recoloured or deleted in the app: that is on Burrow's Users page.
The chip label can still be changed (Settings → Users → tap one).

A Planner 1.x server still works, by hand: its address as before, the token
blank.

## Check

    java -version          # 21
    android info           # shows /opt/android-sdk
    adb devices            # lists the phone when plugged in
    cd ~/Git/planner/android && ./gradlew assembleDebug
