using Goggles.Core.Api.Gameplay.Models;
using Goggles.Core.Galaxy;

namespace Goggles.Core.Tests.Galaxy;

public sealed class GameplayLedgerTests : IDisposable
{
    private const ulong UserId = 48485266454929432;
    private const string ClientId = "52472569771423029";

    private static readonly DateTimeOffset Earlier = new(2026, 7, 31, 15, 36, 58, TimeSpan.Zero);
    private static readonly DateTimeOffset Later = new(2026, 12, 5, 10, 0, 0, TimeSpan.Zero);

    private readonly string _root = Directory.CreateTempSubdirectory("goggles-ledger").FullName;

    public void Dispose() => Directory.Delete(_root, recursive: true);

    [Fact]
    public async Task Pending_changes_survive_a_reload()
    {
        var ledger = await LoadAsync();
        ledger.ReplaceAchievements(Online(new GalaxyAchievement { Id = 1, Key = "first" }));
        ledger.Unlock(1, Later);
        ledger.UpdateStat(7, GalaxyStatType.Int, 3);
        await ledger.SaveAsync(TestContext.Current.CancellationToken);

        var reloaded = await LoadAsync();

        Assert.True(reloaded.HasAchievements);
        Assert.Equal(Later, Assert.Single(reloaded.PendingAchievements()).UnlockedAt);
        Assert.Equal(3, Assert.Single(reloaded.PendingStats()).Value);
    }

    [Fact]
    public async Task GOG_is_the_truth_except_where_a_change_has_not_reached_it()
    {
        var ledger = await LoadAsync();
        ledger.ReplaceAchievements(Online(
            new GalaxyAchievement { Id = 1 },
            new GalaxyAchievement { Id = 2 }));
        ledger.Unlock(1, Later);

        ledger.ReplaceAchievements(Online(
            new GalaxyAchievement { Id = 1, Name = "renamed" },
            new GalaxyAchievement { Id = 2, UnlockedAt = Earlier }));

        Assert.Collection(
            ledger.Achievements,
            pending =>
            {
                Assert.Equal("renamed", pending.Name);
                Assert.Equal(Later, pending.UnlockedAt);
            },
            fromElsewhere => Assert.Equal(Earlier, fromElsewhere.UnlockedAt));
    }

    [Fact]
    public async Task An_unlock_keeps_its_first_date()
    {
        var ledger = await LoadAsync();
        ledger.ReplaceAchievements(Online(new GalaxyAchievement { Id = 1, UnlockedAt = Earlier }));

        Assert.False(ledger.Unlock(1, Later));
        Assert.False(ledger.HasPendingChanges);
    }

    [Fact]
    public async Task A_change_made_while_the_last_one_was_being_sent_stays_pending()
    {
        var ledger = await LoadAsync();
        ledger.UpdateStat(7, GalaxyStatType.Int, 3);
        var sent = ledger.PendingStats();

        ledger.UpdateStat(7, GalaxyStatType.Int, 4);
        ledger.MarkSent([], sent);

        Assert.Equal(4, Assert.Single(ledger.PendingStats()).Value);
    }

    [Fact]
    public async Task A_clear_is_a_change_to_send()
    {
        var ledger = await LoadAsync();
        ledger.ReplaceAchievements(Online(new GalaxyAchievement { Id = 1, UnlockedAt = Earlier }));

        Assert.True(ledger.Clear(1));
        Assert.Null(Assert.Single(ledger.PendingAchievements()).UnlockedAt);
    }

    [Theory]
    [InlineData("../../escape")]
    [InlineData("")]
    public async Task A_client_id_that_is_not_a_number_never_becomes_a_path(string clientId)
    {
        var ledger = await GameplayLedger.LoadAsync(_root, UserId, clientId, TestContext.Current.CancellationToken);
        ledger.UpdateStat(7, GalaxyStatType.Int, 3);
        await ledger.SaveAsync(TestContext.Current.CancellationToken);

        Assert.Null(ledger.Path);
        Assert.Empty(Directory.EnumerateFileSystemEntries(_root));
    }

    [Fact]
    public async Task An_unreadable_file_reads_as_empty()
    {
        var ledger = await LoadAsync();
        Directory.CreateDirectory(Path.GetDirectoryName(ledger.Path!)!);
        await File.WriteAllTextAsync(ledger.Path!, "{ not json", TestContext.Current.CancellationToken);

        var reloaded = await LoadAsync();

        Assert.False(reloaded.HasAchievements);
        Assert.Empty(reloaded.Achievements);
    }

    private Task<GameplayLedger> LoadAsync() =>
        GameplayLedger.LoadAsync(_root, UserId, ClientId, TestContext.Current.CancellationToken);

    private static GalaxyAchievements Online(params GalaxyAchievement[] items) => new() { Mode = "all_visible", Items = items };
}
