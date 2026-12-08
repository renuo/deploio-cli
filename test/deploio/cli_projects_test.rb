# frozen_string_literal: true

require "test_helper"
require "stringio"

class CLIProjectsTest < Minitest::Test
  def test_projects_list_executes_correct_nctl_command
    out, = capture_io do
      Deploio::Commands::Projects.start(["list", "--dry-run"])
    end

    assert_match(/nctl get projects -o json/, out)
  end

  def test_projects_via_main_cli_executes_correct_nctl_command
    out, = capture_io do
      Deploio::CLI.start(["projects", "--dry-run"])
    end

    assert_match(/nctl get projects -o json/, out)
  end

  def test_projects_tag_sets_labels
    out, = capture_io do
      Deploio::Commands::Projects.start(["tag", "myproject", "internal", "team=web", "--dry-run"])
    end

    assert_match(/nctl update project myproject --label internal= --label team=web/, out)
  end

  def test_projects_untag_removes_labels
    out, = capture_io do
      Deploio::Commands::Projects.start(["untag", "myproject", "internal", "--dry-run"])
    end

    assert_match(/nctl update project myproject --label internal-/, out)
  end

  def test_projects_list_filters_by_tag
    out, = capture_io do
      Deploio::Commands::Projects.start(["list", "--tag", "internal", "--dry-run"])
    end

    assert_match(/nctl get projects -o json -l internal/, out)
  end
end
