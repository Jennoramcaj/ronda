<?php

namespace Database\Seeders;

use App\Models\Author;
use App\Models\Post;
use Illuminate\Database\Seeder;

class DatabaseSeeder extends Seeder
{
    public function run(): void
    {
        // Faker draws from mt_rand, so a fixed seed makes every run identical.
        fake()->seed(20261207);

        Author::factory(12)->has(Post::factory(3))->create();
    }
}
