using System.Collections.Specialized;
using CommunityToolkit.Mvvm.Input;
using Goggles.Desktop.Services;

namespace Goggles.Desktop.ViewModels;

/// <summary>
/// The Downloads screen: the queue, in the order it will run, and what finished recently. Each row
/// can be paused, resumed, moved or cancelled; the order is kept across restarts.
/// </summary>
public partial class DownloadsViewModel : ViewModelBase
{
    private readonly InstallJobs _installs;
    private readonly HomeViewModel _home;

    public DownloadsViewModel(InstallJobs installs, HomeViewModel home)
    {
        _installs = installs;
        _home = home;
        installs.Queue.CollectionChanged += OnChanged;
        installs.Finished.CollectionChanged += OnChanged;
    }

    public IReadOnlyCollection<InstallJob> Queue => _installs.Queue;

    public IReadOnlyCollection<InstallJob> Finished => _installs.Finished;

    public bool HasQueue => _installs.Queue.Count > 0;

    public bool HasFinished => _installs.Finished.Count > 0;

    public bool IsEmpty => !HasQueue && !HasFinished;

    public bool HasPaused => _installs.Queue.Any(job => job.IsPaused);

    /// <summary>"2 waiting · 1 paused" under the heading.</summary>
    public string Summary
    {
        get
        {
            var waiting = _installs.Queue.Count(job => job.IsQueued);
            var paused = _installs.Queue.Count(job => job.IsPaused);
            var downloading = _installs.Queue.Any(job => job.IsDownloading);
            var parts = new List<string>();
            if (downloading)
            {
                parts.Add("1 downloading");
            }

            if (waiting > 0)
            {
                parts.Add($"{waiting} waiting");
            }

            if (paused > 0)
            {
                parts.Add($"{paused} paused");
            }

            return parts.Count == 0 ? "Nothing in the queue" : string.Join(" · ", parts);
        }
    }

    private void OnChanged(object? sender, NotifyCollectionChangedEventArgs e)
    {
        // A job's own state changes the summary too; rows subscribe for that.
        if (e.NewItems is not null)
        {
            foreach (InstallJob job in e.NewItems)
            {
                job.PropertyChanged -= OnJobChanged;
                job.PropertyChanged += OnJobChanged;
            }
        }

        Refresh();
    }

    private void OnJobChanged(object? sender, System.ComponentModel.PropertyChangedEventArgs e)
    {
        if (e.PropertyName == nameof(InstallJob.State))
        {
            Refresh();
        }
    }

    private void Refresh()
    {
        OnPropertyChanged(nameof(HasQueue));
        OnPropertyChanged(nameof(HasFinished));
        OnPropertyChanged(nameof(IsEmpty));
        OnPropertyChanged(nameof(HasPaused));
        OnPropertyChanged(nameof(Summary));
    }

    [RelayCommand]
    private void Pause(InstallJob job) => _installs.Pause(job);

    [RelayCommand]
    private void Resume(InstallJob job) => _installs.Resume(job);

    [RelayCommand]
    private void ResumeAll() => _installs.ResumeAll();

    [RelayCommand]
    private void Cancel(InstallJob job) => _installs.Cancel(job);

    [RelayCommand]
    private void MoveUp(InstallJob job) => _installs.MoveUp(job);

    [RelayCommand]
    private void MoveDown(InstallJob job) => _installs.MoveDown(job);

    [RelayCommand]
    private void MoveToTop(InstallJob job) => _installs.MoveToTop(job);

    [RelayCommand]
    private void ClearFinished() => _installs.ClearFinished();

    [RelayCommand]
    private void OpenGame(InstallJob job) => _home.OpenGame(job.ProductId);

    /// <summary>Drag and drop: <paramref name="job"/> dropped where <paramref name="target"/> is.</summary>
    public void Drop(InstallJob job, InstallJob target)
    {
        var index = _installs.Queue.IndexOf(target);
        if (index >= 0)
        {
            _installs.MoveTo(job, index);
        }
    }
}
