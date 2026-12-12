using Avalonia;
using Avalonia.Controls;
using Avalonia.Input;
using Goggles.Desktop.ViewModels;

namespace Goggles.Desktop.Views;

public partial class HomeView : UserControl
{
    private readonly List<KeyBinding> _shortcuts = [];
    private TopLevel? _window;

    public HomeView() => InitializeComponent();

    /// <summary>
    /// ⌘1–3 switch places and ⌘, opens Settings, as in any Mac app (Ctrl elsewhere). Put on the
    /// window rather than this view: a view's key bindings only fire while something inside it has
    /// focus, and right after launch nothing does.
    /// </summary>
    protected override void OnAttachedToVisualTree(VisualTreeAttachmentEventArgs e)
    {
        base.OnAttachedToVisualTree(e);
        if (DataContext is not HomeViewModel home || TopLevel.GetTopLevel(this) is not { } window)
        {
            return;
        }

        var modifier = OperatingSystem.IsMacOS() ? KeyModifiers.Meta : KeyModifiers.Control;
        _shortcuts.AddRange(
        [
            new KeyBinding { Gesture = new KeyGesture(Key.D1, modifier), Command = home.ShowLibraryCommand },
            new KeyBinding { Gesture = new KeyGesture(Key.D2, modifier), Command = home.ShowDownloadsCommand },
            new KeyBinding { Gesture = new KeyGesture(Key.D3, modifier), Command = home.ShowSettingsCommand },
            new KeyBinding { Gesture = new KeyGesture(Key.OemComma, modifier), Command = home.ShowSettingsCommand },
        ]);
        window.KeyBindings.AddRange(_shortcuts);
        _window = window;
    }

    /// <summary>Taken off again at sign-out, so the sign-in page does not answer them.</summary>
    protected override void OnDetachedFromVisualTree(VisualTreeAttachmentEventArgs e)
    {
        foreach (var shortcut in _shortcuts)
        {
            _window?.KeyBindings.Remove(shortcut);
        }

        _shortcuts.Clear();
        _window = null;
        base.OnDetachedFromVisualTree(e);
    }
}
