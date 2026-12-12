using Goggles.Core.Saves;
using Goggles.Desktop.Services;

namespace Goggles.Desktop.ViewModels;

/// <summary>One row of "Restore saves…".</summary>
public sealed class SaveSnapshotItem(SaveSnapshot snapshot)
{
    public SaveSnapshot Snapshot { get; } = snapshot;

    public string When => RelativeTime.Format(Snapshot.TakenAt) + Snapshot.TakenAt.ToLocalTime().ToString(" · d MMM yyyy, HH:mm");

    public string Reason => Snapshot.Reason;

    public string Contents => $"{(Snapshot.Files.Count == 1 ? "1 file" : $"{Snapshot.Files.Count} files")} · {ByteSize.Format(Snapshot.Size)}";
}
