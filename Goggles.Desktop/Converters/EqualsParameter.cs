using System.Globalization;
using Avalonia.Data.Converters;

namespace Goggles.Desktop.Converters;

/// <summary>
/// True when the bound value equals the converter parameter — lets a flyout option mark itself as
/// the current choice (<c>Classes.selected</c>) without a bool property per option.
/// </summary>
public sealed class EqualsParameter : IValueConverter
{
    public static readonly EqualsParameter Instance = new();

    public object? Convert(object? value, Type targetType, object? parameter, CultureInfo culture) =>
        Equals(value, parameter);

    public object? ConvertBack(object? value, Type targetType, object? parameter, CultureInfo culture) =>
        throw new NotSupportedException();
}
