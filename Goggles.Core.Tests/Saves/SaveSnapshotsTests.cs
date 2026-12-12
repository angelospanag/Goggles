using Goggles.Core.Saves;

namespace Goggles.Core.Tests.Saves;

public sealed class SaveSnapshotsTests : IDisposable
{
    private const string UserId = "48485266454929432";
    private const string ClientId = "52472569771423029";

    private readonly string _root = Directory.CreateTempSubdirectory("goggles-snapshots-root").FullName;
    private readonly string _saves = Directory.CreateTempSubdirectory("goggles-snapshots-saves").FullName;
    private readonly FakeTimeProvider _time = new(new DateTimeOffset(2026, 12, 12, 9, 0, 0, TimeSpan.Zero));
    private readonly SaveSnapshots _snapshots;

    public SaveSnapshotsTests() => _snapshots = new SaveSnapshots(_root, _time);

    public void Dispose()
    {
        Directory.Delete(_root, recursive: true);
        Directory.Delete(_saves, recursive: true);
    }

    private IReadOnlyList<SaveFolder> Folders => [new SaveFolder("saves", _saves)];

    private void Write(string relative, string content)
    {
        var path = Path.Combine(_saves, relative);
        Directory.CreateDirectory(Path.GetDirectoryName(path)!);
        File.WriteAllText(path, content);
    }

    private SaveSnapshot? Take(string reason = "Before sync", int keep = 10)
    {
        var snapshot = _snapshots.Take(UserId, ClientId, null, Folders, reason, keep);
        _time.Advance(TimeSpan.FromMinutes(1));
        return snapshot;
    }

    [Fact]
    public void A_snapshot_lists_every_save_file_by_its_cloud_name()
    {
        Write("slot1.sav", "one");
        Write("profiles/me.cfg", "cfg");

        var snapshot = Assert.IsType<SaveSnapshot>(Take());

        Assert.Equal(["saves/profiles/me.cfg", "saves/slot1.sav"], snapshot.Files.Select(file => file.Name));
        Assert.Equal(6, snapshot.Size);
    }

    [Fact]
    public void Nothing_to_keep_takes_no_snapshot()
    {
        Assert.Null(Take());
        Assert.Empty(_snapshots.List(UserId, ClientId, null));
    }

    [Fact]
    public void Saves_that_did_not_change_take_no_second_snapshot()
    {
        Write("slot1.sav", "one");
        Take();

        Assert.Null(Take());
        Assert.Single(_snapshots.List(UserId, ClientId, null));
    }

    [Fact]
    public void Unchanged_files_are_stored_once_across_snapshots()
    {
        Write("big.sav", new string('x', 4096));
        Write("slot1.sav", "one");
        Take();
        Write("slot1.sav", "two");
        Take();

        var objects = Directory.GetFiles(Path.Combine(_snapshots.DirectoryFor(UserId, ClientId, null), "objects"));
        Assert.Equal(3, objects.Length);
    }

    [Fact]
    public void Only_the_newest_are_kept_with_the_contents_they_use()
    {
        for (var lap = 1; lap <= 5; lap++)
        {
            Write("slot1.sav", $"lap {lap}");
            Take(keep: 2);
        }

        var kept = _snapshots.List(UserId, ClientId, null);
        Assert.Equal(2, kept.Count);
        Assert.True(string.CompareOrdinal(kept[0].Id, kept[1].Id) > 0);

        var objects = Directory.GetFiles(Path.Combine(_snapshots.DirectoryFor(UserId, ClientId, null), "objects"));
        Assert.Equal(2, objects.Length);
    }

    [Fact]
    public void Restoring_snapshots_what_is_there_first_and_deletes_nothing()
    {
        Write("slot1.sav", "good");
        var good = Assert.IsType<SaveSnapshot>(Take());
        Write("slot1.sav", "ruined");
        Write("slot2.sav", "new since");

        var written = _snapshots.Restore(UserId, ClientId, null, good.Id, Folders, keep: 10);

        Assert.Equal(1, written);
        Assert.Equal("good", File.ReadAllText(Path.Combine(_saves, "slot1.sav")));
        Assert.Equal("new since", File.ReadAllText(Path.Combine(_saves, "slot2.sav")));

        var undo = _snapshots.List(UserId, ClientId, null)[0];
        Assert.Equal("Before restore", undo.Reason);
        Assert.Equal(2, undo.Files.Count);
    }

    [Fact]
    public void A_snapshot_whose_contents_are_gone_restores_nothing()
    {
        Write("slot1.sav", "good");
        var good = Assert.IsType<SaveSnapshot>(Take());
        Write("slot1.sav", "now");
        foreach (var path in Directory.GetFiles(Path.Combine(_snapshots.DirectoryFor(UserId, ClientId, null), "objects")))
        {
            File.Delete(path);
        }

        Assert.Throws<InvalidDataException>(() => _snapshots.Restore(UserId, ClientId, null, good.Id, Folders, keep: 10));
        Assert.Equal("now", File.ReadAllText(Path.Combine(_saves, "slot1.sav")));
    }

    [Fact]
    public void Each_bottle_keeps_its_own_snapshots()
    {
        Write("slot1.sav", "one");
        _snapshots.Take(UserId, ClientId, "/bottles/a/drive_c/users/crossover", Folders, "Before sync", 10);

        Assert.Empty(_snapshots.List(UserId, ClientId, "/bottles/b/drive_c/users/crossover"));
        Assert.Single(_snapshots.List(UserId, ClientId, "/bottles/a/drive_c/users/crossover"));
    }

    [Fact]
    public void Ids_that_are_not_numbers_are_refused()
    {
        Assert.Throws<ArgumentException>(() => _snapshots.DirectoryFor("../..", ClientId, null));
    }
}
