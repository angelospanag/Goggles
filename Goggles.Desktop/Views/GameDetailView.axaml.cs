using Avalonia;
using Avalonia.Controls;
using Avalonia.Input;
using Avalonia.Interactivity;
using Goggles.Desktop.ViewModels;

namespace Goggles.Desktop.Views;

public partial class GameDetailView : UserControl
{
    private TopLevel? _window;

    public GameDetailView() => InitializeComponent();

    /// <summary>
    /// The screenshot viewer's keys — arrows to step, Escape to close it or Restore saves — caught on
    /// the window as they tunnel down, before focus navigation claims the arrows for itself, and only
    /// while one of the two is open so the rest of the page keeps its keys.
    /// </summary>
    protected override void OnAttachedToVisualTree(VisualTreeAttachmentEventArgs e)
    {
        base.OnAttachedToVisualTree(e);
        _window = TopLevel.GetTopLevel(this);
        _window?.AddHandler(KeyDownEvent, OnWindowKeyDown, RoutingStrategies.Tunnel);
    }

    protected override void OnDetachedFromVisualTree(VisualTreeAttachmentEventArgs e)
    {
        _window?.RemoveHandler(KeyDownEvent, OnWindowKeyDown);
        _window = null;
        base.OnDetachedFromVisualTree(e);
    }

    private void OnWindowKeyDown(object? sender, KeyEventArgs e)
    {
        // A page kept alive behind another tab must not take keys meant for what is showing.
        if (DataContext is not GameDetailViewModel page || !IsEffectivelyVisible)
        {
            return;
        }

        if (page.IsViewerOpen)
        {
            e.Handled = e.Key switch
            {
                Key.Left => Run(page.PreviousInViewerCommand),
                Key.Right => Run(page.NextInViewerCommand),
                Key.Escape => Run(page.CloseViewerCommand),
                _ => false,
            };
        }
        else if (page.IsRestoreOpen && e.Key == Key.Escape)
        {
            e.Handled = Run(page.CloseRestoreCommand);
        }
    }

    private static bool Run(System.Windows.Input.ICommand command)
    {
        command.Execute(null);
        return true;
    }
}
