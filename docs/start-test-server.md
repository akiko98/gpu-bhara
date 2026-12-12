# Start the test server (no programming needed)

The host's app needs a GPU Bhara server to sign up with and report to. Pick
**one** of these two ways. Both take about 15 minutes.

| | A. Your own Windows PC | B. A rented server (VPS) |
| --- | --- | --- |
| Cost | Free | About US$6 a month (DigitalOcean's 1 GB plan), billed hourly; delete it after the test |
| Works when | Your PC is on and the window is open | Always |
| Good for | A short trial, an evening or a weekend | A trial of several days |

## A. On your own Windows PC (free, for a short trial)

This uses **bore.pub**, a free public tunnel, so the host can reach your PC
without any router settings. The connection stays encrypted end to end; the
tunnel only passes it along.

1. Press the **Start** button, type **PowerShell**, and open **Windows PowerShell**.
2. Copy this line, paste it into the blue window (right-click pastes) and press **Enter**:

   ```powershell
   irm https://raw.githubusercontent.com/akiko98/gpu-bhara/main/scripts/start-test-server.ps1 | iex
   ```

3. When it says **KEEP THIS WINDOW OPEN**, open **https://localhost:8443/admin**
   in your browser. Click **Advanced**, then **Continue to localhost**
   (the warning is expected: the server makes its own certificate).
4. Paste the **admin password** shown in the PowerShell window and press **Open**.
5. Press **Download GPUBhara-Host.zip** and send the file to your host
   (WhatsApp, Messenger or Google Drive).

Next time, run the same line again: the address stays the same, so the host's
app keeps working. If it says the address is new, send the host a fresh zip.

While the host is testing, keep your PC awake (Settings > System > Power >
Sleep: Never).

## B. On a rented server (VPS), for a longer trial

1. Make an account at [DigitalOcean](https://www.digitalocean.com) (any
   provider with Ubuntu works: Vultr, Linode, Hetzner…). An international
   debit/credit card (for example a dual-currency card) is usually needed.
2. Create a **Droplet**: image **Ubuntu 24.04**, region **Singapore**, plan
   **Basic, Regular, $6/month (1 GB)**. For login, choose **Password** and set
   one. Press **Create**.
3. When it is ready, copy its **IP address**, then click **Console** (or
   "Access" > "Launch Droplet Console"). A black terminal window opens.
4. Copy this line, paste it into that window and press **Enter**:

   ```bash
   curl -fsSL https://raw.githubusercontent.com/akiko98/gpu-bhara/main/scripts/setup-server.sh | sudo bash
   ```

5. At the end it prints the **admin page address** and **admin password**.
   Open the address in your browser, click **Advanced** > **Continue**,
   paste the password.
6. Press **Download GPUBhara-Host.zip** and send the file to your host.

If the admin page does not open from your browser, the provider's firewall
blocks port 8443: add a rule allowing TCP 8443 in their control panel.

When the test is over, **destroy the Droplet** so it stops costing money.

## Then

Watch the host's PC appear on the admin page: see
[testing-with-a-host.md](testing-with-a-host.md) for what to look for and
what to ask the host afterwards.
