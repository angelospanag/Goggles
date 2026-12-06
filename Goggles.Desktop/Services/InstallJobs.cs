using System.Diagnostics;
using CommunityToolkit.Mvvm.ComponentModel;
using Goggles.Core.Api;
using Goggles.Core.Api.Auth;
using Goggles.Core.Downloads;
using Goggles.Core.Installs;
using Goggles.Core.Manifests;
using Goggles.Core.Setup;
using Goggles.Desktop.ViewModels;

namespace Goggles.Desktop.Services;

/// <summary>
/// The installs in progress, keyed by product id. Owned by the library screen rather than a game's
/// page, because a page is thrown away when the user goes back to the grid and the download must
/// carry on without it; reopening the page attaches to the running job.
/// </summary>
public sealed class InstallJobs(DownloadEngine downloads, UnfinishedInstalls unfinished, GameSetup setup)
{
    private readonly Dictionary<long, InstallJob> _running = [];

    /// <summary>Raised on the UI thread when a job starts.</summary>
    public event EventHandler<InstallJob>? Started;

    /// <summary>Raised on the UI thread when a job succeeds, fails or is cancelled.</summary>
    public event EventHandler<InstallJob>? Finished;

    public InstallJob? Find(long productId) => _running.GetValueOrDefault(productId);

    /// <summary>Starts installing, or returns the job already installing this product. Call it
    /// from the UI thread: progress is reported back to the thread that started the job.</summary>
    /// <param name="removeAfter">For an update: files the new build no longer has, deleted once it
    /// is complete — never before, so a failed update leaves the old build runnable.</param>
    public InstallJob Start(long productId, ResolvedBuild build, string installPath, IReadOnlyList<string>? removeAfter = null)
    {
        if (_running.TryGetValue(productId, out var existing))
        {
            return existing;
        }

        var job = new InstallJob(productId);
        _running[productId] = job;
        Started?.Invoke(this, job);
        _ = RunAsync(job, build, installPath, removeAfter ?? []);
        return job;
    }

    /// <summary>Cancels every install, for sign-out: the secure links belong to the session.</summary>
    public void CancelAll()
    {
        foreach (var job in _running.Values)
        {
            job.Cancel();
        }
    }

    private async Task RunAsync(InstallJob job, ResolvedBuild build, string installPath, IReadOnlyList<string> removeAfter)
    {
        try
        {
            // Until it completes, the folder can hold GOG's marker without the game: not installed.
            unfinished.Mark(job.ProductId, installPath);

            // Progress<T> hops back to the UI thread for us, so the job can touch bindings.
            var report = await downloads.DownloadAsync(
                build,
                installPath,
                new Progress<DownloadProgress>(job.OnProgress),
                job.CancellationToken,
                setup.SupportDirectoryFor(job.ProductId));

            var removed = GameUpdater.RemoveFiles(installPath, removeAfter);
            unfinished.Clear(job.ProductId);

            job.Succeed(report.ChunksDownloaded == 0 && removed == 0
                ? "Already up to date"
                : $"Installed {GameDetailViewModel.Bytes(report.BytesWritten)} in {report.Duration.TotalSeconds:N1}s");
        }
        catch (OperationCanceledException)
        {
            job.Fail(progressText: "Cancelled — resume by installing again", error: null);
        }
        // Nothing awaits this task, so anything not caught here would be lost silently.
        catch (Exception exception) when (exception is HttpRequestException or InvalidDataException
                                              or IOException or GogApiException or GogAuthException
                                              or InvalidOperationException or UnauthorizedAccessException)
        {
            job.Fail(progressText: null, error: exception.Message);
        }
        finally
        {
            _running.Remove(job.ProductId);
            job.Dispose();
            Finished?.Invoke(this, job);
        }
    }
}

/// <summary>One install, observable by whichever game page and tile are showing it.</summary>
public sealed partial class InstallJob(long productId) : ObservableObject, IDisposable
{
    /// <summary>How often the progress bar is allowed to move, in milliseconds.</summary>
    private const long ProgressIntervalMs = 50;

    private readonly CancellationTokenSource _cancellation = new();
    private readonly Stopwatch _sinceLastProgress = Stopwatch.StartNew();

    public long ProductId { get; } = productId;

    [ObservableProperty]
    public partial double Progress { get; private set; }

    [ObservableProperty]
    public partial string? ProgressText { get; private set; } = "Starting…";

    [ObservableProperty]
    public partial bool IsRunning { get; private set; } = true;

    public bool Succeeded { get; private set; }

    public string? Error { get; private set; }

    internal CancellationToken CancellationToken => _cancellation.Token;

    public void Cancel()
    {
        if (IsRunning)
        {
            _cancellation.Cancel();
        }
    }

    /// <summary>
    /// Throttled: a large build reports thousands of chunks, and repainting for each one would cost
    /// more than the download.
    /// </summary>
    internal void OnProgress(DownloadProgress progress)
    {
        var finished = progress.ChunksCompleted == progress.TotalChunks;

        if (!finished && _sinceLastProgress.ElapsedMilliseconds < ProgressIntervalMs)
        {
            return;
        }

        _sinceLastProgress.Restart();
        Progress = progress.Fraction;
        ProgressText =
            $"{progress.Fraction:P0} · {progress.ChunksCompleted:N0}/{progress.TotalChunks:N0} chunks · " +
            $"{GameDetailViewModel.Bytes(progress.BytesCompleted)} of {GameDetailViewModel.Bytes(progress.TotalBytes)}";
    }

    internal void Succeed(string progressText)
    {
        Succeeded = true;
        Progress = 1;
        ProgressText = progressText;
        IsRunning = false;
    }

    internal void Fail(string? progressText, string? error)
    {
        Error = error;
        ProgressText = progressText;
        IsRunning = false;
    }

    public void Dispose() => _cancellation.Dispose();
}
