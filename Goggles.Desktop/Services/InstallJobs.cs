using System.Collections.ObjectModel;
using System.Diagnostics;
using Avalonia.Media.Imaging;
using CommunityToolkit.Mvvm.ComponentModel;
using Goggles.Core.Api;
using Goggles.Core.Api.Auth;
using Goggles.Core.Downloads;
using Goggles.Core.Installs;
using Goggles.Core.Manifests;
using Goggles.Core.Setup;

namespace Goggles.Desktop.Services;

/// <summary>
/// The download queue: installs and updates in order, one downloading at a time. Owned by the home
/// screen for the whole signed-in session, so a download carries on whichever screen is showing;
/// a game's page attaches to its job when opened.
/// </summary>
/// <remarks>
/// <para>
/// One at a time because the engine already fills the connection with parallel chunk requests, and
/// two games sharing it would both finish later than either would alone.
/// </para>
/// <para>
/// Pausing cancels the download and keeps it in the queue. Nothing more is needed to resume: the
/// engine re-hashes what is on disk and fetches only the chunks that are missing. The queue itself
/// is kept in <c>downloads.json</c>, so it survives a restart — paused, so starting the app never
/// starts a download nobody asked for just then.
/// </para>
/// </remarks>
public sealed class InstallJobs
{
    /// <summary>How many finished downloads the Downloads screen remembers.</summary>
    private const int FinishedToKeep = 20;

    private readonly DownloadEngine _downloads;
    private readonly UnfinishedInstalls _unfinished;
    private readonly GameSetup _setup;
    private readonly DownloadQueueFile _file;
    private readonly Func<QueuedDownload, CancellationToken, Task<ResolvedBuild>> _resolve;
    private readonly Problems _problems;
    private InstallJob? _running;

    /// <param name="resolve">Resolves a build again for a download restored after a restart.</param>
    public InstallJobs(
        DownloadEngine downloads,
        UnfinishedInstalls unfinished,
        GameSetup setup,
        DownloadQueueFile file,
        Func<QueuedDownload, CancellationToken, Task<ResolvedBuild>> resolve,
        Problems problems)
    {
        _downloads = downloads;
        _unfinished = unfinished;
        _setup = setup;
        _file = file;
        _resolve = resolve;
        _problems = problems;
    }

    /// <summary>Waiting, downloading and paused, in the order they will run.</summary>
    public ObservableCollection<InstallJob> Queue { get; } = [];

    /// <summary>Completed, failed and cancelled downloads, newest first.</summary>
    public ObservableCollection<InstallJob> Finished { get; } = [];

    /// <summary>Raised on the UI thread when a job joins the queue.</summary>
    public event EventHandler<InstallJob>? Started;

    /// <summary>Raised on the UI thread when a job leaves the queue: succeeded, failed or cancelled.</summary>
    public event EventHandler<InstallJob>? Ended;

    public InstallJob? Find(long productId) => Queue.FirstOrDefault(job => job.ProductId == productId);

    /// <summary>
    /// Puts the downloads left over from the last run back in the queue, paused. Call once, from the
    /// UI thread, before anything is started.
    /// </summary>
    public void Restore()
    {
        foreach (var entry in _file.Load())
        {
            if (Find(entry.ProductId) is null)
            {
                var job = new InstallJob(entry.ProductId, entry.Title, entry.Os, entry.BuildId, entry.InstallPath, entry.RemoveAfter);
                job.SetState(InstallState.Paused, "Paused — resume to continue");
                Queue.Add(job);
                Started?.Invoke(this, job);
            }
        }
    }

    /// <summary>
    /// Queues an install or update, or returns the job already queued for this product (resuming it
    /// if it was paused). Call from the UI thread: progress is reported back to it.
    /// </summary>
    /// <param name="removeAfter">For an update: files the new build no longer has, deleted once it
    /// is complete — never before, so a failed update leaves the old build runnable.</param>
    public InstallJob Start(
        long productId,
        string title,
        string os,
        ResolvedBuild build,
        string installPath,
        IReadOnlyList<string>? removeAfter = null)
    {
        if (Find(productId) is { } existing)
        {
            Resume(existing);
            return existing;
        }

        var job = new InstallJob(productId, title, os, build.BuildId, installPath, removeAfter ?? []) { Build = build };
        Queue.Add(job);
        Started?.Invoke(this, job);
        Persist();
        Pump();
        return job;
    }

    public void Pause(InstallJob job)
    {
        if (job.State == InstallState.Downloading)
        {
            job.RequestPause();
        }
        else if (job.State == InstallState.Queued)
        {
            job.SetState(InstallState.Paused, "Paused");
            Persist();
        }
    }

    public void Resume(InstallJob job)
    {
        if (job.State != InstallState.Paused)
        {
            return;
        }

        job.SetState(InstallState.Queued, "Waiting to download");
        Persist();
        Pump();
    }

    public void ResumeAll()
    {
        foreach (var job in Queue.Where(job => job.State == InstallState.Paused).ToList())
        {
            job.SetState(InstallState.Queued, "Waiting to download");
        }

        Persist();
        Pump();
    }

    /// <summary>Stops and forgets a download. Its files stay; installing again picks up from them.</summary>
    public void Cancel(InstallJob job)
    {
        if (job.State == InstallState.Downloading)
        {
            job.RequestCancel();
            return;
        }

        if (Queue.Remove(job))
        {
            job.Finish(InstallState.Cancelled, "Cancelled — installing again picks up where it stopped", error: null);
            Archive(job);
            Persist();
        }
    }

    /// <summary>Moves a waiting download one place earlier; never ahead of the one downloading.</summary>
    public void MoveUp(InstallJob job) => MoveTo(job, Queue.IndexOf(job) - 1);

    public void MoveDown(InstallJob job) => MoveTo(job, Queue.IndexOf(job) + 1);

    /// <summary>Makes a download the next to run.</summary>
    public void MoveToTop(InstallJob job) => MoveTo(job, 0);

    /// <summary>Moves a waiting download to <paramref name="index"/> — what drag and drop calls.</summary>
    public void MoveTo(InstallJob job, int index)
    {
        var from = Queue.IndexOf(job);
        var first = _running is not null && Queue.Contains(_running) ? 1 : 0;
        if (from < 0 || ReferenceEquals(job, _running))
        {
            return;
        }

        index = Math.Clamp(index, first, Queue.Count - 1);
        if (index != from)
        {
            Queue.Move(from, index);
            Persist();
        }
    }

    public void ClearFinished() => Finished.Clear();

    /// <summary>For sign-out: stops everything and forgets the queue, which belongs to the account.
    /// Interrupted installs are still recorded as unfinished, so their pages offer to resume.</summary>
    public void CancelAll()
    {
        foreach (var job in Queue.ToList())
        {
            if (ReferenceEquals(job, _running))
            {
                job.RequestCancel();
            }
            else
            {
                Queue.Remove(job);
                Ended?.Invoke(this, job);
            }
        }

        _file.Save([]);
    }

    private void Pump()
    {
        if (_running is not null || Queue.FirstOrDefault(job => job.State == InstallState.Queued) is not { } next)
        {
            return;
        }

        // The one downloading goes first in the list, where the Downloads screen shows it large.
        Queue.Move(Queue.IndexOf(next), 0);
        _running = next;
        _ = RunAsync(next);
    }

    private async Task RunAsync(InstallJob job)
    {
        var token = job.BeginRun();
        try
        {
            job.SetState(InstallState.Downloading, "Preparing…");
            job.Build ??= await _resolve(job.ToQueued(), token);

            // Until it completes, the folder can hold GOG's marker without the game: not installed.
            _unfinished.Mark(job.ProductId, job.InstallPath);

            // Progress<T> hops back to the UI thread for us, so the job can touch bindings.
            var report = await _downloads.DownloadAsync(
                job.Build,
                job.InstallPath,
                new Progress<DownloadProgress>(job.OnProgress),
                token,
                _setup.SupportDirectoryFor(job.ProductId));

            var removed = GameUpdater.RemoveFiles(job.InstallPath, job.RemoveAfter);
            _unfinished.Clear(job.ProductId);

            job.Finish(
                InstallState.Completed,
                report.ChunksDownloaded == 0 && removed == 0
                    ? "Already up to date"
                    : $"Installed {ByteSize.Format(report.BytesWritten)} in {Duration(report.Duration)}",
                error: null);
        }
        catch (OperationCanceledException) when (job.IsPauseRequested)
        {
            job.SetState(InstallState.Paused, "Paused — resume to continue");
        }
        catch (OperationCanceledException)
        {
            job.Finish(InstallState.Cancelled, "Cancelled — installing again picks up where it stopped", error: null);
        }
        // Nothing awaits this task, so anything not caught here would be lost silently.
        catch (Exception exception) when (exception is HttpRequestException or InvalidDataException
                                              or IOException or GogApiException or GogAuthException
                                              or InvalidOperationException or UnauthorizedAccessException
                                              or NotSupportedException)
        {
            job.Finish(InstallState.Failed, progressText: null, error: exception.Message);
            _problems.Report(
                $"{job.Title} could not be installed",
                exception.Message,
                exception.ToString());
        }
        finally
        {
            job.EndRun();
            _running = null;
            if (job.State != InstallState.Paused && Queue.Remove(job))
            {
                Archive(job);
            }

            Persist();
            Pump();
        }
    }

    private void Archive(InstallJob job)
    {
        Finished.Insert(0, job);
        while (Finished.Count > FinishedToKeep)
        {
            Finished.RemoveAt(Finished.Count - 1);
        }

        Ended?.Invoke(this, job);
    }

    private void Persist() => _file.Save(Queue.Select(job => job.ToQueued()));

    private static string Duration(TimeSpan duration) => duration.TotalMinutes >= 1
        ? $"{(int)duration.TotalMinutes} min {duration.Seconds} s"
        : $"{duration.TotalSeconds:N1} s";
}

public enum InstallState
{
    Queued,
    Downloading,
    Paused,
    Completed,
    Failed,
    Cancelled,
}

/// <summary>One install or update, observable by its game page, its tile and the Downloads screen.</summary>
public sealed partial class InstallJob : ObservableObject
{
    /// <summary>How often the progress bar is allowed to move, in milliseconds.</summary>
    private const long ProgressIntervalMs = 100;

    /// <summary>How much each new speed sample counts against the running average.</summary>
    private const double SpeedSmoothing = 0.25;

    private readonly Stopwatch _sinceLastProgress = Stopwatch.StartNew();
    private CancellationTokenSource? _run;
    private long _lastNetworkBytes;
    private double _bytesPerSecond;

    internal InstallJob(long productId, string title, string os, string buildId, string installPath, IReadOnlyList<string> removeAfter)
    {
        ProductId = productId;
        Title = title;
        Os = os;
        BuildId = buildId;
        InstallPath = installPath;
        RemoveAfter = removeAfter;
        ProgressText = "Waiting to download";
    }

    public long ProductId { get; }

    public string Title { get; }

    public string Os { get; }

    public string BuildId { get; }

    public string InstallPath { get; }

    public IReadOnlyList<string> RemoveAfter { get; }

    /// <summary>Null for a download restored after a restart, until it runs and resolves again.</summary>
    internal ResolvedBuild? Build { get; set; }

    public string PlatformName => Os switch
    {
        "osx" => "macOS",
        "linux" => "Linux",
        _ => "Windows",
    };

    public bool IsUpdate => RemoveAfter.Count > 0;

    /// <summary>The game's cover, when the library has it, for the Downloads screen.</summary>
    [ObservableProperty]
    public partial Bitmap? Cover { get; set; }

    [ObservableProperty]
    [NotifyPropertyChangedFor(nameof(IsRunning), nameof(IsDownloading), nameof(IsPaused), nameof(IsQueued),
        nameof(Succeeded), nameof(IsFinished))]
    public partial InstallState State { get; private set; } = InstallState.Queued;

    [ObservableProperty]
    public partial double Progress { get; private set; }

    [ObservableProperty]
    public partial string? ProgressText { get; private set; }

    /// <summary>Speed and time left while downloading; empty otherwise.</summary>
    [ObservableProperty]
    public partial string? SpeedText { get; private set; }

    [ObservableProperty]
    public partial string? Error { get; private set; }

    public DateTimeOffset? FinishedAt { get; private set; }

    /// <summary>Still in the queue: waiting, downloading or paused. A game in it is not installed.</summary>
    public bool IsRunning => State is InstallState.Queued or InstallState.Downloading or InstallState.Paused;

    public bool IsDownloading => State == InstallState.Downloading;

    public bool IsPaused => State == InstallState.Paused;

    public bool IsQueued => State == InstallState.Queued;

    public bool IsFinished => !IsRunning;

    public bool Succeeded => State == InstallState.Completed;

    internal bool IsPauseRequested { get; private set; }

    internal QueuedDownload ToQueued() => new()
    {
        ProductId = ProductId,
        Title = Title,
        Os = Os,
        BuildId = BuildId,
        InstallPath = InstallPath,
        RemoveAfter = RemoveAfter,
        IsPaused = State == InstallState.Paused,
    };

    internal CancellationToken BeginRun()
    {
        _run = new CancellationTokenSource();
        IsPauseRequested = false;
        _lastNetworkBytes = 0;
        _bytesPerSecond = 0;
        _sinceLastProgress.Restart();
        return _run.Token;
    }

    internal void EndRun()
    {
        _run?.Dispose();
        _run = null;
        SpeedText = null;
    }

    internal void RequestPause()
    {
        IsPauseRequested = true;
        _run?.Cancel();
    }

    internal void RequestCancel() => _run?.Cancel();

    internal void SetState(InstallState state, string? progressText)
    {
        State = state;
        ProgressText = progressText;
        if (state != InstallState.Downloading)
        {
            SpeedText = null;
        }
    }

    internal void Finish(InstallState state, string? progressText, string? error)
    {
        Error = error;
        FinishedAt = DateTimeOffset.Now;
        if (state == InstallState.Completed)
        {
            Progress = 1;
        }

        SetState(state, progressText);
    }

    /// <summary>
    /// Throttled: a large build reports thousands of chunks, and repainting for each one would cost
    /// more than the download.
    /// </summary>
    internal void OnProgress(DownloadProgress progress)
    {
        var finished = progress.ChunksCompleted == progress.TotalChunks;
        var elapsed = _sinceLastProgress.Elapsed.TotalSeconds;
        if (!finished && elapsed * 1000 < ProgressIntervalMs)
        {
            return;
        }

        _sinceLastProgress.Restart();

        // Only what came over the network counts towards speed: a resumed download re-hashes the
        // chunks it already has, and counting those would report a few seconds of absurd speed.
        var networkBytes = progress.BytesCompleted - progress.BytesSkipped;
        if (elapsed > 0 && networkBytes >= _lastNetworkBytes)
        {
            var sample = (networkBytes - _lastNetworkBytes) / elapsed;
            _bytesPerSecond = _bytesPerSecond == 0 ? sample : (SpeedSmoothing * sample) + ((1 - SpeedSmoothing) * _bytesPerSecond);
        }

        _lastNetworkBytes = networkBytes;

        // A resume starts by re-hashing from the top; the bar holds where it was rather than jump back.
        Progress = Math.Max(Progress, progress.Fraction);
        ProgressText = progress.Fraction + 0.001 < Progress
            ? $"Checking what is already downloaded · {progress.Fraction:P0}"
            : $"{progress.Fraction:P0} · {ByteSize.Format(progress.BytesCompleted)} of {ByteSize.Format(progress.TotalBytes)}";

        SpeedText = _bytesPerSecond < 1 ? null : $"{ByteSize.Rate(_bytesPerSecond)}{TimeLeft(progress)}";
    }

    private string TimeLeft(DownloadProgress progress)
    {
        var seconds = (progress.TotalBytes - progress.BytesCompleted) / _bytesPerSecond;
        return seconds switch
        {
            < 1 => "",
            < 60 => " · under a minute left",
            < 3600 => $" · {Math.Ceiling(seconds / 60):N0} min left",
            _ => $" · {seconds / 3600:N1} h left",
        };
    }
}
