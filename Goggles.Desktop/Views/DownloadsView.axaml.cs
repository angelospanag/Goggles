using Avalonia;
using Avalonia.Controls;
using Avalonia.Input;
using Avalonia.VisualTree;
using Goggles.Desktop.Services;
using Goggles.Desktop.ViewModels;

namespace Goggles.Desktop.Views;

/// <summary>
/// Reordering by dragging a row's handle. Done with pointer capture rather than the platform's drag
/// and drop: the row never leaves the window, so there is nothing for the system to carry, and the
/// drop target is simply whichever row is under the pointer when it is let go.
/// </summary>
public partial class DownloadsView : UserControl
{
    private InstallJob? _dragging;
    private Border? _target;

    public DownloadsView() => InitializeComponent();

    private void OnGripPressed(object? sender, PointerPressedEventArgs e)
    {
        if (sender is Control { DataContext: InstallJob job } grip && e.GetCurrentPoint(grip).Properties.IsLeftButtonPressed)
        {
            _dragging = job;
            e.Pointer.Capture(grip);
            e.Handled = true;
        }
    }

    private void OnGripMoved(object? sender, PointerEventArgs e)
    {
        if (_dragging is null)
        {
            return;
        }

        var row = RowAt(e.GetPosition(this));
        if (!ReferenceEquals(row, _target))
        {
            _target?.Classes.Remove("dropTarget");
            _target = row?.DataContext is InstallJob over && !ReferenceEquals(over, _dragging) ? row : null;
            _target?.Classes.Add("dropTarget");
        }
    }

    private void OnGripReleased(object? sender, PointerReleasedEventArgs e)
    {
        if (_dragging is { } job && _target?.DataContext is InstallJob target && DataContext is DownloadsViewModel downloads)
        {
            downloads.Drop(job, target);
        }

        _target?.Classes.Remove("dropTarget");
        _target = null;
        _dragging = null;
        e.Pointer.Capture(null);
    }

    /// <summary>The queue row under <paramref name="point"/>, if any.</summary>
    private Border? RowAt(Point point) =>
        this.InputHitTest(point) is Visual hit
            ? hit.GetSelfAndVisualAncestors().OfType<Border>().FirstOrDefault(border => border.Classes.Contains("queueRow"))
            : null;
}
