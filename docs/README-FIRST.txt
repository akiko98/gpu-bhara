GPU Bhara Host - test version 0.1
=================================

Thank you for testing GPU Bhara. This version lets you sign up, check your
PC and see how earnings will look. Nobody can connect to your PC yet, and
your PC is never restarted or changed.

HOW TO START
1. Unzip this folder somewhere permanent, for example Documents\GPUBhara.
   Keep all the files together.
2. Double-click "GPU Bhara Host.exe".
   If Windows shows "Windows protected your PC", click "More info", then
   "Run anyway". (The test version is not code-signed yet.)
3. Sign up with your mobile number. The test server shows the code on screen
   instead of sending an SMS.
4. Go to "Check my PC" and press "Check hardware", then "Test internet".
   Close big downloads first, and use a cable to the router if you can.
5. On "Home", press "Start renting" to mark your PC as available.

WHAT RUNS IN THE BACKGROUND
A small program, gpubhara-agent.exe, reports your PC's health (graphics card
temperature and load, power state) to GPU Bhara every 10 seconds. It only
makes outgoing connections; it never opens a port on your PC. It starts with
Windows; you can switch that off under Settings.

TO REMOVE IT
Settings > untick "Start the agent when Windows starts" and press "Sign out".
Then end "gpubhara-agent.exe" in Task Manager and delete this folder and
%LOCALAPPDATA%\GPUBhara.

PROBLEMS?
Settings > "Show agent log" shows what the agent is doing. Send a screenshot
of it to the person who gave you this app.
