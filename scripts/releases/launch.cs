// Build as a Windows GUI executable. Start and taskbar pins point to this file
// in the install root, independently of the current Electron release.
using System;
using System.Diagnostics;
using System.IO;
using System.Text.RegularExpressions;
using System.Windows.Forms;

[assembly: System.Reflection.AssemblyTitle("Agent Orchestrator")]
[assembly: System.Reflection.AssemblyProduct("Agent Orchestrator")]

static class Launcher
{
    static int Main(string[] args)
    {
        bool queryPrograms = args.Length == 1 && args[0] == "--programs";
        try
        {
            // Older installations start the first updated desktop via launch.cmd.
            // Let that desktop locate the installer's shortcut even on redirected profiles.
            if (queryPrograms)
            {
                var programs = Environment.GetFolderPath(Environment.SpecialFolder.Programs);
                if (String.IsNullOrEmpty(programs)) return 1;
                var bytes = System.Text.Encoding.UTF8.GetBytes(programs);
                using (var pipe = Console.OpenStandardOutput())
                    pipe.Write(bytes, 0, bytes.Length);
                return 0;
            }
            var root = AppDomain.CurrentDomain.BaseDirectory;
            // Read only the active version. Never fall back to the previous
            // line if activation was interrupted or the pointer is invalid.
            string tag;
            using (var reader = File.OpenText(Path.Combine(root, "versions")))
                tag = reader.ReadLine();
            const string number = @"(?:0|[1-9][0-9]*)";
            const string identifier = @"(?:" + number + @"|[0-9A-Za-z-]*[A-Za-z-][0-9A-Za-z-]*)";
            const string pattern = @"\Av" + number + @"\." + number + @"\." + number +
                "(?:-" + identifier + @"(?:\." + identifier + @")*)?\z";
            if (tag == null || !Regex.IsMatch(tag, pattern))
                throw new InvalidDataException("Invalid active client version.");

            var data = Environment.GetEnvironmentVariable("AO_THIN_DATA_DIR");
            if (String.IsNullOrEmpty(data))
                data = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.UserProfile), ".ao", "thin-client");
            if (!Regex.IsMatch(data, @"\A(?:[a-zA-Z]:[\\/]|\\\\)"))
                throw new InvalidDataException("AO_THIN_DATA_DIR must be an absolute path.");

            var start = new ProcessStartInfo {
                FileName = Path.Combine(root, "releases", tag, @"frontend\out\ao-remote-win32-x64\ao-remote.exe"),
                WorkingDirectory = root,
                UseShellExecute = false,
                CreateNoWindow = true
            };
            var env = start.EnvironmentVariables;
            env["AO_MANAGED_CLIENT_ROOT"] = root;
            env["AO_CLIENT_TAG"] = tag;
            env["AO_THIN_DATA_DIR"] = data;
            env["AO_DATA_DIR"] = data;
            env.Remove("ELECTRON_RUN_AS_NODE");
            env.Remove("CHROME_DEVEL_SANDBOX");
            Process.Start(start).Dispose();
            return 0;
        }
        catch (Exception error)
        {
            if (queryPrograms) return 1;
            MessageBox.Show(error.Message, "Cannot start Agent Orchestrator", MessageBoxButtons.OK, MessageBoxIcon.Error);
            return 1;
        }
    }
}
